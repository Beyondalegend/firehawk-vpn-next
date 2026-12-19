package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

type fakeRuntimeAdapter struct {
	mu             sync.Mutex
	running        bool
	pendingRestart bool
	applySeq       uint64
	completedSeq   uint64
	lastErr        error
	restartCalls   int
	nodeStates     map[int]struct {
		state  string
		reason string
	}
}

func (f *fakeRuntimeAdapter) IsRunning() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.running }

func (f *fakeRuntimeAdapter) HasPendingRestart() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pendingRestart
}

func (f *fakeRuntimeAdapter) CurrentApplySeq() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.applySeq
}

func (f *fakeRuntimeAdapter) LastCompletedSeq() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.completedSeq
}

func (f *fakeRuntimeAdapter) LastError() error { f.mu.Lock(); defer f.mu.Unlock(); return f.lastErr }

func (f *fakeRuntimeAdapter) SetToNeedRestart() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pendingRestart = true
	f.restartCalls++
}

func (f *fakeRuntimeAdapter) NodeTargetState(nodeID int, _ *model.ResellerOperation) (string, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.nodeStates != nil {
		if st, ok := f.nodeStates[nodeID]; ok {
			return st.state, st.reason
		}
	}
	return RuntimeSyncQueued, "awaiting node ack"
}

func (f *fakeRuntimeAdapter) setNodeState(nodeID int, state, reason string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.nodeStates == nil {
		f.nodeStates = make(map[int]struct {
			state  string
			reason string
		})
	}
	f.nodeStates[nodeID] = struct {
		state  string
		reason string
	}{state: state, reason: reason}
}

type stubProvisioner struct {
	createFn func(ctx context.Context, payload *ClientCreatePayload) (bool, *ClientNodeApplyResponse, error)
	updateFn func(email string, updated model.Client, limitHwid int, presentKeys []string) (bool, *ClientNodeApplyResponse, error)
	deleteFn func(ctx context.Context, email string, keepTraffic bool) (bool, *ClientNodeApplyResponse, error)
}

func (p *stubProvisioner) Create(ctx context.Context, payload *ClientCreatePayload) (bool, *ClientNodeApplyResponse, error) {
	return p.createFn(ctx, payload)
}

func (p *stubProvisioner) Update(email string, updated model.Client, limitHwid int, presentKeys []string) (bool, *ClientNodeApplyResponse, error) {
	return p.updateFn(email, updated, limitHwid, presentKeys)
}

func (p *stubProvisioner) Delete(ctx context.Context, email string, keepTraffic bool) (bool, *ClientNodeApplyResponse, error) {
	return p.deleteFn(ctx, email, keepTraffic)
}

func setupResellerTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "reseller-test.db")
	t.Setenv("FIREHAWK_DB_FOLDER", filepath.Dir(dbPath))
	if err := database.InitDB(dbPath); err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	db := database.GetDB()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	// Seed baseline admin + VLESS inbound with valid empty settings JSON.
	if err := db.Create(&model.User{Username: "superadmin", Password: "hashed-existing-password"}).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := db.Create(&model.Inbound{
		Remark:         "Main-VLESS",
		Protocol:       model.VLESS,
		Port:           443,
		Tag:            "in-443",
		Enable:         true,
		Settings:       `{"clients":[],"decryption":"none","fallbacks":[]}`,
		StreamSettings: `{"network":"tcp","security":"none"}`,
		Sniffing:       `{"enabled":true,"destOverride":["http","tls"]}`,
	}).Error; err != nil {
		t.Fatalf("seed inbound: %v", err)
	}
	// Run additive reseller migrations again to verify idempotency.
	if err := db.AutoMigrate(&model.Reseller{}, &model.ResellerClient{}, &model.ResellerLedger{}, &model.ResellerAuditLog{}, &model.ResellerOperation{}, &model.ResellerOperationTarget{}); err != nil {
		t.Fatalf("idempotent migrate: %v", err)
	}
	return db
}

func inboundHasClientEmail(t *testing.T, db *gorm.DB, inboundID int, email string) bool {
	t.Helper()
	var inb model.Inbound
	if err := db.First(&inb, inboundID).Error; err != nil {
		t.Fatalf("load inbound %d: %v", inboundID, err)
	}
	var parsed struct {
		Clients []model.Client `json:"clients"`
	}
	if err := json.Unmarshal([]byte(inb.Settings), &parsed); err != nil {
		t.Fatalf("parse inbound settings JSON: %v (%s)", err, inb.Settings)
	}
	for _, c := range parsed.Clients {
		if c.Email == email {
			return true
		}
	}
	return false
}

func inboundClientEnabled(t *testing.T, db *gorm.DB, inboundID int, email string) (bool, bool) {
	t.Helper()
	var inb model.Inbound
	if err := db.First(&inb, inboundID).Error; err != nil {
		t.Fatalf("load inbound %d: %v", inboundID, err)
	}
	var parsed struct {
		Clients []model.Client `json:"clients"`
	}
	if err := json.Unmarshal([]byte(inb.Settings), &parsed); err != nil {
		t.Fatalf("parse inbound settings: %v", err)
	}
	for _, c := range parsed.Clients {
		if c.Email == email {
			return true, c.Enable
		}
	}
	return false, false
}

func TestResellerMigrationPreservesExistingData(t *testing.T) {
	db := setupResellerTestDB(t)
	var users, inbounds int64
	if err := db.Model(&model.User{}).Count(&users).Error; err != nil || users < 1 {
		t.Fatalf("expected preserved admin user, got %d (err=%v)", users, err)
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
	if _, err := svc.CreateReseller(ResellerCreateInput{Username: "alice", Password: "AnotherPass!123"}, adminMeta); !errors.Is(err, ErrResellerConflict) {
		t.Fatalf("expected ErrResellerConflict, got %v", err)
	}
	authed, err := svc.Authenticate("alice", "StrongPass!123", "10.0.0.5", "ua")
	if err != nil || authed.Id != r.Id {
		t.Fatalf("Authenticate failed: %v", err)
	}
	if _, err := svc.Authenticate("alice", "WrongPass!", "10.0.0.5", "ua"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}
	oldEpoch := authed.LoginEpoch
	if err := svc.SuspendReseller(r.Id, "overdue", adminMeta); err != nil {
		t.Fatalf("SuspendReseller: %v", err)
	}
	reloaded, _ := svc.GetReseller(r.Id)
	if reloaded.Active || reloaded.LoginEpoch != oldEpoch+1 {
		t.Fatalf("expected inactive and incremented epoch")
	}
	if _, err := svc.Authenticate("alice", "StrongPass!123", "10.0.0.5", "ua"); !errors.Is(err, ErrResellerSuspended) {
		t.Fatalf("expected ErrResellerSuspended, got %v", err)
	}
	if err := svc.RestoreReseller(r.Id, adminMeta); err != nil {
		t.Fatalf("RestoreReseller: %v", err)
	}
	if _, err := svc.Authenticate("alice", "StrongPass!123", "10.0.0.5", "ua"); err != nil {
		t.Fatalf("expected auth restored, got %v", err)
	}
	logs, err := svc.ListAuditLogs(r.Id, 50, 0)
	if err != nil || len(logs) == 0 {
		t.Fatalf("expected audit logs")
	}
	for _, l := range logs {
		if strings.Contains(l.DetailJSON, "StrongPass!123") || strings.Contains(l.DetailJSON, r.PasswordHash) {
			t.Fatalf("audit log leaked secret: %s", l.DetailJSON)
		}
	}
}

func TestResellerRealClientServiceAndLegacyJSONSync(t *testing.T) {
	db := setupResellerTestDB(t)
	svc := NewResellerServiceWithDB(db)
	rt := &fakeRuntimeAdapter{running: false, applySeq: 5, completedSeq: 5}
	svc.SetRuntimeAdapter(rt)

	adminMeta := AuditMeta{ActorType: ActorAdmin, ActorID: 1, IP: "127.0.0.1"}
	r1, err := svc.CreateReseller(ResellerCreateInput{
		Username:           "real_r1",
		Password:           "StrongPass!123",
		MaxClients:         2,
		AllowedInbounds:    []int{1},
		BaseClientFeeCents: 100,
		PricePerGBCents:    10,
		PricePerMonthCents: 200,
	}, adminMeta)
	if err != nil {
		t.Fatalf("create r1: %v", err)
	}
	r2, err := svc.CreateReseller(ResellerCreateInput{
		Username:        "real_r2",
		Password:        "StrongPass!123",
		AllowedInbounds: []int{1},
	}, adminMeta)
	if err != nil {
		t.Fatalf("create r2: %v", err)
	}
	if _, err := svc.AdjustBalance(r1.Id, BalanceAdjustmentInput{DeltaCents: 1000, Kind: LedgerKindTopup, IdempotencyKey: "top-1", Description: "seed"}, adminMeta); err != nil {
		t.Fatalf("topup: %v", err)
	}
	// Duplicate top-up must NOT double-credit.
	if _, err := svc.AdjustBalance(r1.Id, BalanceAdjustmentInput{DeltaCents: 1000, Kind: LedgerKindTopup, IdempotencyKey: "top-1", Description: "dup"}, adminMeta); err != nil {
		t.Fatalf("dup topup: %v", err)
	}

	r1Meta := AuditMeta{ActorType: ActorReseller, ActorID: r1.Id, IP: "10.0.0.1"}
	r2Meta := AuditMeta{ActorType: ActorReseller, ActorID: r2.Id, IP: "10.0.0.2"}

	// Create client via REAL ClientService + InboundService (Xray stopped -> MUST be "queued", never "synced").
	ctx := context.Background()
	res, err := svc.CreateClient(ctx, r1.Id, ResellerCreateClientInput{
		Email:          "vless-user@r1",
		InboundIDs:     []int{1},
		QuotaGB:        10,
		Months:         1,
		IdempotencyKey: "idem-create-1",
	}, r1Meta)
	if err != nil {
		t.Fatalf("CreateClient via real ClientService: %v", err)
	}
	if res.RuntimeSync != RuntimeSyncQueued || res.Operation.Status != OpStatusPendingSync {
		t.Fatalf("expected queued/pending_sync when Xray is stopped, got sync=%s status=%s", res.RuntimeSync, res.Operation.Status)
	}
	if res.Client.UUID == "" || res.Client.SubID == "" {
		t.Fatalf("expected protocol-minted UUID & SubID, got %+v", res.Client)
	}
	if !inboundHasClientEmail(t, db, 1, "vless-user@r1") {
		t.Fatalf("expected client synced into legacy inbounds.settings JSON")
	}
	r1After, _ := svc.GetReseller(r1.Id)
	if r1After.BalanceCents != 600 {
		t.Fatalf("expected balance 600 (1000 - 400), got %d", r1After.BalanceCents)
	}

	// Retry with same idempotency key MUST NOT duplicate client or double-charge.
	dupRes, err := svc.CreateClient(ctx, r1.Id, ResellerCreateClientInput{
		Email:          "vless-user@r1",
		InboundIDs:     []int{1},
		QuotaGB:        10,
		Months:         1,
		IdempotencyKey: "idem-create-1",
	}, r1Meta)
	if err != nil || dupRes.Operation.Id != res.Operation.Id {
		t.Fatalf("idempotent retry failed: err=%v op=%+v", err, dupRes)
	}
	r1After, _ = svc.GetReseller(r1.Id)
	if r1After.BalanceCents != 600 {
		t.Fatalf("expected balance still 600 after idempotent retry, got %d", r1After.BalanceCents)
	}

	// Reconcile stays queued until Xray confirms reload past TargetXraySeq.
	rec1, err := svc.ReconcileOperation(r1.Id, res.Operation.Id, r1Meta)
	if err != nil || rec1.RuntimeState != RuntimeSyncQueued {
		t.Fatalf("expected reconcile to remain queued while Xray stopped, got %+v err=%v", rec1, err)
	}
	rt.mu.Lock()
	rt.running = true
	rt.pendingRestart = false
	rt.completedSeq = 6
	rt.mu.Unlock()
	rec2, err := svc.ReconcileOperation(r1.Id, res.Operation.Id, r1Meta)
	if err != nil || rec2.RuntimeState != RuntimeSyncSynced || rec2.Status != OpStatusCompleted {
		t.Fatalf("expected reconcile to confirm synced/completed, got %+v err=%v", rec2, err)
	}

	// Cross-reseller isolation: r2 cannot read, update, renew, or delete r1's client.
	if _, err := svc.GetClient(r2.Id, res.Client.ClientId); !errors.Is(err, ErrResellerClientFound) {
		t.Fatalf("cross-reseller GetClient allowed: %v", err)
	}
	disable := false
	if _, err := svc.UpdateClient(ctx, r2.Id, res.Client.ClientId, ResellerUpdateClientInput{Enable: &disable}, OpTypeClientSuspend, r2Meta); !errors.Is(err, ErrResellerClientFound) {
		t.Fatalf("cross-reseller Suspend allowed: %v", err)
	}
	if _, err := svc.RenewClient(ctx, r2.Id, res.Client.ClientId, 1, 0, "x-renew", r2Meta); !errors.Is(err, ErrResellerClientFound) {
		t.Fatalf("cross-reseller Renew allowed: %v", err)
	}
	if _, err := svc.DeleteClient(ctx, r2.Id, res.Client.ClientId, r2Meta); !errors.Is(err, ErrResellerClientFound) {
		t.Fatalf("cross-reseller Delete allowed: %v", err)
	}

	// Suspend & restore sync into legacy inbounds.settings JSON.
	if _, err := svc.UpdateClient(ctx, r1.Id, res.Client.ClientId, ResellerUpdateClientInput{Enable: &disable}, OpTypeClientSuspend, r1Meta); err != nil {
		t.Fatalf("Suspend client: %v", err)
	}
	if found, enabled := inboundClientEnabled(t, db, 1, "vless-user@r1"); !found || enabled {
		t.Fatalf("expected legacy JSON client disabled, found=%v enabled=%v", found, enabled)
	}
	enable := true
	if _, err := svc.UpdateClient(ctx, r1.Id, res.Client.ClientId, ResellerUpdateClientInput{Enable: &enable}, OpTypeClientRestore, r1Meta); err != nil {
		t.Fatalf("Restore client: %v", err)
	}
	if found, enabled := inboundClientEnabled(t, db, 1, "vless-user@r1"); !found || !enabled {
		t.Fatalf("expected legacy JSON client re-enabled, found=%v enabled=%v", found, enabled)
	}

	// Renew debits 300 cents (1mo*200 + 10GB*10) and updates client quota.
	renewRes, err := svc.RenewClient(ctx, r1.Id, res.Client.ClientId, 1, 10, "idem-renew-1", r1Meta)
	if err != nil {
		t.Fatalf("RenewClient: %v", err)
	}
	if renewRes.Client.TotalGB != 20*gbBytes {
		t.Fatalf("expected 20GB quota after renew, got %d", renewRes.Client.TotalGB)
	}
	r1After, _ = svc.GetReseller(r1.Id)
	if r1After.BalanceCents != 300 {
		t.Fatalf("expected balance 300 after renew, got %d", r1After.BalanceCents)
	}

	// Seed local Xray traffic in client_traffics and verify delete archives it and cleans legacy JSON.
	db.Model(&xray.ClientTraffic{}).Where("email = ?", "vless-user@r1").Updates(map[string]any{"up": 1000, "down": 2500})
	st, err := svc.GetStats(r1.Id)
	if err != nil || st.TrafficUsedBytes != 3500 {
		t.Fatalf("expected traffic 3500 from client_traffics, got %+v err=%v", st, err)
	}
	if _, err := svc.DeleteClient(ctx, r1.Id, res.Client.ClientId, r1Meta); err != nil {
		t.Fatalf("DeleteClient: %v", err)
	}
	if inboundHasClientEmail(t, db, 1, "vless-user@r1") {
		t.Fatalf("expected deleted client removed from legacy inbounds.settings JSON")
	}
	r1After, _ = svc.GetReseller(r1.Id)
	if r1After.ArchivedUsedBytes != 3500 {
		t.Fatalf("expected archived bytes 3500, got %d", r1After.ArchivedUsedBytes)
	}
}

func TestResellerFailureRefundAndPartialRuntimeFailure(t *testing.T) {
	db := setupResellerTestDB(t)
	svc := NewResellerServiceWithDB(db)
	rt := &fakeRuntimeAdapter{running: true, applySeq: 1, completedSeq: 1}
	svc.SetRuntimeAdapter(rt)
	adminMeta := AuditMeta{ActorType: ActorAdmin, ActorID: 1}

	r, err := svc.CreateReseller(ResellerCreateInput{
		Username:           "comp_r1",
		Password:           "StrongPass!123",
		AllowedInbounds:    []int{1},
		BaseClientFeeCents: 200,
	}, adminMeta)
	if err != nil {
		t.Fatalf("create reseller: %v", err)
	}
	if _, err := svc.AdjustBalance(r.Id, BalanceAdjustmentInput{DeltaCents: 500, Kind: LedgerKindTopup, Description: "seed"}, adminMeta); err != nil {
		t.Fatalf("topup: %v", err)
	}
	rMeta := AuditMeta{ActorType: ActorReseller, ActorID: r.Id}

	// Case 1: Pre-commit provisioning failure (no client created) -> MUST refund.
	svc.SetClientProvisioner(&stubProvisioner{
		createFn: func(context.Context, *ClientCreatePayload) (bool, *ClientNodeApplyResponse, error) {
			return false, nil, errors.New("validation rejected before commit")
		},
	})
	failRes, err := svc.CreateClient(context.Background(), r.Id, ResellerCreateClientInput{
		Email:          "refund-me@test",
		InboundIDs:     []int{1},
		QuotaGB:        1,
		Months:         1,
		IdempotencyKey: "fail-pre",
	}, rMeta)
	if err == nil {
		t.Fatalf("expected error")
	}
	if failRes.Operation.FinancialState != FinStateRefunded || failRes.Operation.Status != OpStatusRefunded {
		t.Fatalf("expected refunded operation, got %+v", failRes.Operation)
	}
	after, _ := svc.GetReseller(r.Id)
	if after.BalanceCents != 500 {
		t.Fatalf("expected balance restored to 500 after refund, got %d", after.BalanceCents)
	}

	// Case 2: Partial failure AFTER DB commit (e.g., remote node fan-out error) -> MUST NOT auto-refund!
	realProv := &defaultResellerClientProvisioner{}
	svc.SetClientProvisioner(&stubProvisioner{
		createFn: func(ctx context.Context, payload *ClientCreatePayload) (bool, *ClientNodeApplyResponse, error) {
			_, rep, _ := realProv.Create(ctx, payload)
			return true, rep, errors.New("node-2 fan-out timeout")
		},
	})
	partRes, err := svc.CreateClient(context.Background(), r.Id, ResellerCreateClientInput{
		Email:          "partial-fanout@test",
		InboundIDs:     []int{1},
		QuotaGB:        1,
		Months:         1,
		IdempotencyKey: "fail-fanout",
	}, rMeta)
	if err == nil {
		t.Fatalf("expected partial fan-out error")
	}
	if partRes.Operation.FinancialState != FinStateCommitted || partRes.Operation.DBState != DBStateSucceeded || partRes.Operation.RuntimeState != RuntimeSyncFailed || partRes.Operation.Status != OpStatusPendingSync {
		t.Fatalf("unexpected partial failure op state: %+v", partRes.Operation)
	}
	after, _ = svc.GetReseller(r.Id)
	if after.BalanceCents != 300 {
		t.Fatalf("expected balance debited (300) while client stays provisioned, got %d", after.BalanceCents)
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
