package service

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestResellerSecurityAndBillingHardening(t *testing.T) {
	db := setupResellerTestDB(t)
	svc := NewResellerServiceWithDB(db)
	rt := &fakeRuntimeAdapter{running: true, applySeq: 5, completedSeq: 5}
	svc.SetRuntimeAdapter(rt)
	svc.SetClientProvisioner(&stubProvisioner{
		createFn: func(_ context.Context, p *ClientCreatePayload) (bool, *ClientNodeApplyResponse, error) {
			id := seedMultiNodeClientRow(t, svc, p.Client.Email, p.InboundIds)
			if err := db.Model(&model.ClientRecord{}).Where("id = ?", id).Updates(map[string]any{
				"total_gb":    p.Client.TotalGB,
				"expiry_time": p.Client.ExpiryTime,
			}).Error; err != nil {
				t.Fatalf("update seeded client quota/expiry: %v", err)
			}
			return false, nil, nil
		},
		updateFn: func(_ string, _ model.Client, _ int, _ []string) (bool, *ClientNodeApplyResponse, error) {
			return false, nil, nil
		},
		deleteFn: func(_ context.Context, _ string, _ bool) (bool, *ClientNodeApplyResponse, error) {
			return false, nil, nil
		},
	})

	// 1. Overflow in CalculateClientCostCentsChecked must return ErrInvalidInput, never 0.
	overflowReseller := &model.Reseller{PricePerGBCents: math.MaxInt64/2 + 10, PricePerMonthCents: 100}
	if _, err := CalculateClientCostCentsChecked(overflowReseller, 4, 0); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected overflow error, got %v", err)
	}
	if _, err := CalculateClientCostCentsChecked(&model.Reseller{BaseClientFeeCents: math.MaxInt64, PricePerMonthCents: 1}, 0, 1); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected add overflow error, got %v", err)
	}

	adminMeta := AuditMeta{ActorType: ActorAdmin, ActorID: 1}
	resellerExpiry := time.Now().Add(90 * 24 * time.Hour).UnixMilli()
	r, err := svc.CreateReseller(ResellerCreateInput{
		Username:           "sec_reseller",
		Password:           "StrongPass!123",
		AllowedInbounds:    []int{1},
		QuotaMode:          ResellerQuotaModeAllocation,
		TotalQuotaBytes:    20 * gbBytes,
		ExpiryTime:         resellerExpiry,
		BaseClientFeeCents: 50,
		PricePerGBCents:    10,
		PricePerMonthCents: 100,
	}, adminMeta)
	if err != nil {
		t.Fatalf("create reseller: %v", err)
	}
	if _, err := svc.AdjustBalance(r.Id, BalanceAdjustmentInput{DeltaCents: 1000, Kind: LedgerKindTopup, Description: "seed"}, adminMeta); err != nil {
		t.Fatalf("topup: %v", err)
	}
	rMeta := AuditMeta{ActorType: ActorReseller, ActorID: r.Id}
	ctx := context.Background()

	// 2. Oversized idempotency key (>128 bytes) must be rejected, not truncated.
	if _, err := svc.CreateClient(ctx, r.Id, ResellerCreateClientInput{
		Email: "idem@sec", InboundIDs: []int{1}, QuotaGB: 1, Months: 1, IdempotencyKey: strings.Repeat("k", 129),
	}, rMeta); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for oversized idempotency key, got %v", err)
	}

	// 3. Unlimited quotaGB=0 in allocation mode must be rejected.
	if _, err := svc.CreateClient(ctx, r.Id, ResellerCreateClientInput{
		Email: "unlim@sec", InboundIDs: []int{1}, QuotaGB: 0, Months: 1,
	}, rMeta); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded for unlimited client in allocation mode, got %v", err)
	}

	// 4. Negative expiryTime must be rejected.
	if _, err := svc.CreateClient(ctx, r.Id, ResellerCreateClientInput{
		Email: "neg@sec", InboundIDs: []int{1}, QuotaGB: 1, ExpiryTime: -1,
	}, rMeta); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for negative expiryTime, got %v", err)
	}

	// 5. Explicit expiryTime with months=0 MUST bill derived months (2 months for 45 days).
	explicitExpiry := time.Now().Add(45 * 24 * time.Hour).UnixMilli()
	res, err := svc.CreateClient(ctx, r.Id, ResellerCreateClientInput{
		Email: "explicit@sec", InboundIDs: []int{1}, QuotaGB: 5, Months: 0, ExpiryTime: explicitExpiry,
	}, rMeta)
	if err != nil {
		t.Fatalf("explicit expiry create: %v", err)
	}
	wantCost := int64(50 + 5*10 + 2*100) // base + 5GB + 2 billed months = 300
	if res.Operation.CostCents != wantCost {
		t.Fatalf("explicit expiry billing bypass: cost=%d, want %d", res.Operation.CostCents, wantCost)
	}

	// 6. Expiry beyond reseller ExpiryTime must be rejected.
	tooFar := resellerExpiry + 24*time.Hour.Milliseconds()
	if _, err := svc.CreateClient(ctx, r.Id, ResellerCreateClientInput{
		Email: "far@sec", InboundIDs: []int{1}, QuotaGB: 1, Months: 0, ExpiryTime: tooFar,
	}, rMeta); !errors.Is(err, ErrResellerExpired) {
		t.Fatalf("expected ErrResellerExpired for expiry beyond reseller limit, got %v", err)
	}

	// 7. UpdateClient must block free quota increase, finite->unlimited quota, and free expiry extension.
	cid := res.Client.ClientId
	higherGB := int64(10)
	if _, err := svc.UpdateClient(ctx, r.Id, cid, ResellerUpdateClientInput{QuotaGB: &higherGB}, OpTypeClientUpdate, rMeta); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("UpdateClient allowed free quota increase: %v", err)
	}
	zeroGB := int64(0)
	if _, err := svc.UpdateClient(ctx, r.Id, cid, ResellerUpdateClientInput{QuotaGB: &zeroGB}, OpTypeClientUpdate, rMeta); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("UpdateClient allowed finite->unlimited quota: %v", err)
	}
	laterExp := explicitExpiry + 10*24*time.Hour.Milliseconds()
	if _, err := svc.UpdateClient(ctx, r.Id, cid, ResellerUpdateClientInput{ExpiryTime: &laterExp}, OpTypeClientUpdate, rMeta); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("UpdateClient allowed free expiry extension: %v", err)
	}
	zeroExp := int64(0)
	if _, err := svc.UpdateClient(ctx, r.Id, cid, ResellerUpdateClientInput{ExpiryTime: &zeroExp}, OpTypeClientUpdate, rMeta); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("UpdateClient allowed finite->unlimited expiry: %v", err)
	}

	// 8. RenewClient overflow must fail cleanly with ErrInvalidInput.
	if _, err := svc.RenewClient(ctx, r.Id, cid, 0, math.MaxInt64/2, "", rMeta); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on RenewClient quota overflow, got %v", err)
	}

	// 9. Usage-mode TotalQuotaBytes must be enforced in RenewClient.
	ru, err := svc.CreateReseller(ResellerCreateInput{
		Username:        "usage_reseller",
		Password:        "StrongPass!123",
		AllowedInbounds: []int{1},
		QuotaMode:       ResellerQuotaModeUsage,
		TotalQuotaBytes: 100,
	}, adminMeta)
	if err != nil {
		t.Fatalf("create usage reseller: %v", err)
	}
	ruMeta := AuditMeta{ActorType: ActorReseller, ActorID: ru.Id}
	uRes, err := svc.CreateClient(ctx, ru.Id, ResellerCreateClientInput{
		Email: "usage@sec", InboundIDs: []int{1}, QuotaGB: 1, Months: 1,
	}, ruMeta)
	if err != nil {
		t.Fatalf("create usage client: %v", err)
	}
	if err := db.Model(&model.Reseller{}).Where("id = ?", ru.Id).Update("archived_used_bytes", 150).Error; err != nil {
		t.Fatalf("update archived_used_bytes: %v", err)
	}
	if _, err := svc.RenewClient(ctx, ru.Id, uRes.Client.ClientId, 1, 0, "", ruMeta); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded on usage-mode RenewClient, got %v", err)
	}

	// 10. DeleteClient must enforce reseller active status at service layer.
	if err := svc.SuspendReseller(r.Id, "test suspend", adminMeta); err != nil {
		t.Fatalf("suspend reseller: %v", err)
	}
	if _, err := svc.DeleteClient(ctx, r.Id, cid, rMeta); !errors.Is(err, ErrResellerSuspended) {
		t.Fatalf("expected ErrResellerSuspended from DeleteClient, got %v", err)
	}
}
