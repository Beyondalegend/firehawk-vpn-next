package service

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func setupResellerTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "reseller-test.db")
	db, err := gorm.Open(sqlite.Open(dbPath+"?_busy_timeout=5000&_journal_mode=WAL"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	// Migrate baseline tables first (simulating an existing installation).
	if err := db.AutoMigrate(&model.User{}, &model.Inbound{}, &model.ClientRecord{}, &model.ClientInbound{}, &model.ClientGlobalTraffic{}); err != nil {
		t.Fatalf("migrate base: %v", err)
	}
	// Seed existing data to verify additive migration preserves it.
	if err := db.Create(&model.User{Username: "superadmin", Password: "hashed-existing-password"}).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := db.Create(&model.Inbound{Remark: "Main-VLESS", Protocol: model.VLESS, Port: 443, Tag: "in-443", Enable: true}).Error; err != nil {
		t.Fatalf("seed inbound: %v", err)
	}
	// Run additive reseller migrations TWICE to prove idempotency.
	for i := range 2 {
		if err := db.AutoMigrate(&model.Reseller{}, &model.ResellerClient{}, &model.ResellerLedger{}, &model.ResellerAuditLog{}); err != nil {
			t.Fatalf("migrate reseller pass %d: %v", i+1, err)
		}
	}
	return db
}

func TestResellerMigrationPreservesExistingData(t *testing.T) {
	db := setupResellerTestDB(t)
	var users int64
	var inbounds int64
	if err := db.Model(&model.User{}).Count(&users).Error; err != nil || users != 1 {
		t.Fatalf("expected 1 preserved user, got %d (err=%v)", users, err)
	}
	if err := db.Model(&model.Inbound{}).Count(&inbounds).Error; err != nil || inbounds != 1 {
		t.Fatalf("expected 1 preserved inbound, got %d (err=%v)", inbounds, err)
	}
}

func TestResellerLifecycleAndAuth(t *testing.T) {
	db := setupResellerTestDB(t)
	svc := NewResellerServiceWithDB(db)
	adminMeta := AuditMeta{ActorType: ActorAdmin, ActorID: 1, IP: "127.0.0.1", UserAgent: "go-test"}

	r, err := svc.CreateReseller(ResellerCreateInput{
		Username:           "alice",
		Password:           "StrongPass!123",
		DisplayName:        "Alice Reseller",
		MaxClients:         2,
		AllowedInbounds:    []int{1},
		Currency:           "usd",
		BaseClientFeeCents: 100,
		PricePerGBCents:    10,
		PricePerMonthCents: 200,
	}, adminMeta)
	if err != nil {
		t.Fatalf("CreateReseller: %v", err)
	}
	if r.PasswordHash == "StrongPass!123" || !strings.HasPrefix(r.PasswordHash, "$2") {
		t.Fatalf("expected bcrypt hash, got %q", r.PasswordHash)
	}
	if r.Currency != "USD" {
		t.Fatalf("expected normalized USD currency, got %q", r.Currency)
	}

	// Duplicate username rejected.
	if _, err := svc.CreateReseller(ResellerCreateInput{Username: "alice", Password: "AnotherPass!123"}, adminMeta); !errors.Is(err, ErrResellerConflict) {
		t.Fatalf("expected ErrResellerConflict, got %v", err)
	}

	// Valid auth.
	authed, err := svc.Authenticate("alice", "StrongPass!123", "10.0.0.5", "ua")
	if err != nil || authed.Id != r.Id {
		t.Fatalf("Authenticate failed: %v", err)
	}
	// Wrong password rejected.
	if _, err := svc.Authenticate("alice", "WrongPass!", "10.0.0.5", "ua"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}

	// Suspend increments login_epoch and blocks auth.
	oldEpoch := authed.LoginEpoch
	if err := svc.SuspendReseller(r.Id, "overdue", adminMeta); err != nil {
		t.Fatalf("SuspendReseller: %v", err)
	}
	reloaded, _ := svc.GetReseller(r.Id)
	if reloaded.Active || reloaded.LoginEpoch != oldEpoch+1 {
		t.Fatalf("expected inactive and incremented epoch, got active=%v epoch=%d", reloaded.Active, reloaded.LoginEpoch)
	}
	if _, err := svc.Authenticate("alice", "StrongPass!123", "10.0.0.5", "ua"); !errors.Is(err, ErrResellerSuspended) {
		t.Fatalf("expected ErrResellerSuspended, got %v", err)
	}

	// Restore re-enables auth.
	if err := svc.RestoreReseller(r.Id, adminMeta); err != nil {
		t.Fatalf("RestoreReseller: %v", err)
	}
	if _, err := svc.Authenticate("alice", "StrongPass!123", "10.0.0.5", "ua"); err != nil {
		t.Fatalf("expected auth restored, got %v", err)
	}

	// Audit logs must not leak password or hash.
	logs, err := svc.ListAuditLogs(r.Id, 50, 0)
	if err != nil || len(logs) == 0 {
		t.Fatalf("expected audit logs, got len=%d err=%v", len(logs), err)
	}
	for _, l := range logs {
		if strings.Contains(l.DetailJSON, "StrongPass!123") || strings.Contains(l.DetailJSON, r.PasswordHash) {
			t.Fatalf("audit log leaked secret: %s", l.DetailJSON)
		}
	}
}

func TestResellerIsolationLimitsAndLedger(t *testing.T) {
	db := setupResellerTestDB(t)
	svc := NewResellerServiceWithDB(db)
	adminMeta := AuditMeta{ActorType: ActorAdmin, ActorID: 1, IP: "127.0.0.1"}

	r1, err := svc.CreateReseller(ResellerCreateInput{
		Username:           "r1",
		Password:           "StrongPass!123",
		MaxClients:         1,
		AllowedInbounds:    []int{1},
		BaseClientFeeCents: 100,
		PricePerGBCents:    10,
		PricePerMonthCents: 200,
	}, adminMeta)
	if err != nil {
		t.Fatalf("create r1: %v", err)
	}
	r2, err := svc.CreateReseller(ResellerCreateInput{
		Username:        "r2",
		Password:        "StrongPass!123",
		AllowedInbounds: []int{1},
	}, adminMeta)
	if err != nil {
		t.Fatalf("create r2: %v", err)
	}

	r1Meta := AuditMeta{ActorType: ActorReseller, ActorID: r1.Id, IP: "10.0.0.1"}
	r2Meta := AuditMeta{ActorType: ActorReseller, ActorID: r2.Id, IP: "10.0.0.2"}

	// Insufficient balance rejected before top-up (100 base + 10*10 + 1*200 = 400 cents).
	if _, err := svc.CreateClient(r1.Id, ResellerCreateClientInput{Email: "c1@test", InboundIDs: []int{1}, QuotaGB: 10, Months: 1}, r1Meta); !errors.Is(err, ErrInsufficientBalance) {
		t.Fatalf("expected ErrInsufficientBalance, got %v", err)
	}

	// Top-up with idempotency key (duplicate call must NOT double-credit).
	e1, err := svc.AdjustBalance(r1.Id, BalanceAdjustmentInput{DeltaCents: 500, Kind: LedgerKindTopup, IdempotencyKey: "topup-1", Description: "Initial credit"}, adminMeta)
	if err != nil {
		t.Fatalf("AdjustBalance: %v", err)
	}
	e2, err := svc.AdjustBalance(r1.Id, BalanceAdjustmentInput{DeltaCents: 500, Kind: LedgerKindTopup, IdempotencyKey: "topup-1", Description: "Duplicate retry"}, adminMeta)
	if err != nil || e1.Id != e2.Id {
		t.Fatalf("idempotency failed: e1=%v e2=%v err=%v", e1.Id, e2.Id, err)
	}
	r1After, _ := svc.GetReseller(r1.Id)
	if r1After.BalanceCents != 500 {
		t.Fatalf("expected balance 500, got %d", r1After.BalanceCents)
	}

	// Disallowed inbound rejected.
	if _, err := svc.CreateClient(r1.Id, ResellerCreateClientInput{Email: "bad-inb@test", InboundIDs: []int{99}, QuotaGB: 1, Months: 1}, r1Meta); !errors.Is(err, ErrInboundNotAllowed) {
		t.Fatalf("expected ErrInboundNotAllowed, got %v", err)
	}

	// Create client succeeds and debits 400 cents (balance -> 100).
	c1, err := svc.CreateClient(r1.Id, ResellerCreateClientInput{Email: "c1@test", InboundIDs: []int{1}, QuotaGB: 10, Months: 1}, r1Meta)
	if err != nil {
		t.Fatalf("CreateClient c1: %v", err)
	}
	r1After, _ = svc.GetReseller(r1.Id)
	if r1After.BalanceCents != 100 {
		t.Fatalf("expected balance 100 after debit, got %d", r1After.BalanceCents)
	}

	// MaxClients=1 enforced.
	if _, err := svc.CreateClient(r1.Id, ResellerCreateClientInput{Email: "c2@test", InboundIDs: []int{1}, QuotaGB: 1, Months: 1}, r1Meta); !errors.Is(err, ErrClientLimitReached) {
		t.Fatalf("expected ErrClientLimitReached, got %v", err)
	}

	// Cross-reseller isolation: r2 cannot read, update, renew, or delete r1's client.
	if _, err := svc.GetClient(r2.Id, c1.ClientId); !errors.Is(err, ErrResellerClientFound) {
		t.Fatalf("cross-reseller GetClient must fail, got %v", err)
	}
	disable := false
	if _, err := svc.UpdateClient(r2.Id, c1.ClientId, ResellerUpdateClientInput{Enable: &disable}, r2Meta); !errors.Is(err, ErrResellerClientFound) {
		t.Fatalf("cross-reseller UpdateClient must fail, got %v", err)
	}
	if _, err := svc.RenewClient(r2.Id, c1.ClientId, 1, 0, r2Meta); !errors.Is(err, ErrResellerClientFound) {
		t.Fatalf("cross-reseller RenewClient must fail, got %v", err)
	}
	if err := svc.DeleteClient(r2.Id, c1.ClientId, r2Meta); !errors.Is(err, ErrResellerClientFound) {
		t.Fatalf("cross-reseller DeleteClient must fail, got %v", err)
	}

	// Verify ownership intact for r1.
	got, err := svc.GetClient(r1.Id, c1.ClientId)
	if err != nil || got.Email != "c1@test" || !got.Enable {
		t.Fatalf("expected r1 client intact, got %+v err=%v", got, err)
	}

	// Stats check.
	st, err := svc.GetStats(r1.Id)
	if err != nil || st.TotalClients != 1 || st.ActiveClients != 1 || st.BalanceCents != 100 {
		t.Fatalf("unexpected stats: %+v err=%v", st, err)
	}
}

func TestResellerConcurrentLedgerNoDoubleSpend(t *testing.T) {
	db := setupResellerTestDB(t)
	svc := NewResellerServiceWithDB(db)
	adminMeta := AuditMeta{ActorType: ActorAdmin, ActorID: 1}

	r, err := svc.CreateReseller(ResellerCreateInput{Username: "race", Password: "StrongPass!123"}, adminMeta)
	if err != nil {
		t.Fatalf("CreateReseller: %v", err)
	}
	if _, err := svc.AdjustBalance(r.Id, BalanceAdjustmentInput{DeltaCents: 100, Kind: LedgerKindTopup, Description: "seed"}, adminMeta); err != nil {
		t.Fatalf("seed balance: %v", err)
	}

	var succeeded atomic.Int32
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := svc.AdjustBalance(r.Id, BalanceAdjustmentInput{
				DeltaCents:  -60,
				Kind:        LedgerKindAdjustment,
				Description: fmt.Sprintf("debit-%d", idx),
			}, adminMeta)
			if err == nil {
				succeeded.Add(1)
			}
		}(i)
	}
	wg.Wait()

	if succeeded.Load() != 1 {
		t.Fatalf("expected exactly 1 debit of 60 from balance 100 to succeed, got %d", succeeded.Load())
	}
	after, _ := svc.GetReseller(r.Id)
	if after.BalanceCents != 40 {
		t.Fatalf("expected final balance 40, got %d", after.BalanceCents)
	}
}

func TestResellerExpiredRejected(t *testing.T) {
	db := setupResellerTestDB(t)
	svc := NewResellerServiceWithDB(db)
	adminMeta := AuditMeta{ActorType: ActorAdmin, ActorID: 1}

	r, err := svc.CreateReseller(ResellerCreateInput{
		Username:   "exp",
		Password:   "StrongPass!123",
		ExpiryTime: time.Now().Add(-time.Hour).UnixMilli(),
	}, adminMeta)
	if err != nil {
		t.Fatalf("CreateReseller: %v", err)
	}
	if _, err := svc.Authenticate(r.Username, "StrongPass!123", "127.0.0.1", "test"); !errors.Is(err, ErrResellerExpired) {
		t.Fatalf("expected ErrResellerExpired, got %v", err)
	}
}
