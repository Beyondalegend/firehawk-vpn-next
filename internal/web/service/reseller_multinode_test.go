package service

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func seedMultiNodeInbound(t *testing.T, svc *ResellerService, tag string, port int, nodeID *int) int {
	t.Helper()
	inb := model.Inbound{
		Remark:         tag,
		Protocol:       model.VLESS,
		Port:           port,
		Tag:            tag,
		Enable:         true,
		NodeID:         nodeID,
		Settings:       `{"clients":[],"decryption":"none","fallbacks":[]}`,
		StreamSettings: `{"network":"tcp","security":"none"}`,
		Sniffing:       `{"enabled":true,"destOverride":["http","tls"]}`,
	}
	if err := svc.db().Create(&inb).Error; err != nil {
		t.Fatalf("seed inbound %s: %v", tag, err)
	}
	return inb.Id
}

func seedMultiNodeClientRow(t *testing.T, svc *ResellerService, email string, inboundIDs []int) int {
	t.Helper()
	cr := model.ClientRecord{Email: email, SubID: "sub-" + email, UUID: "uuid-" + email, Enable: true}
	if err := svc.db().Create(&cr).Error; err != nil {
		t.Fatalf("seed client %s: %v", email, err)
	}
	for _, id := range inboundIDs {
		if err := svc.db().Create(&model.ClientInbound{ClientId: cr.Id, InboundId: id}).Error; err != nil {
			t.Fatalf("link inbound %d: %v", id, err)
		}
	}
	return cr.Id
}

func targetByNode(targets []model.ResellerOperationTarget, kind string, nodeID int) *model.ResellerOperationTarget {
	for i := range targets {
		if targets[i].TargetKind == kind && targets[i].NodeId == nodeID {
			return &targets[i]
		}
	}
	return nil
}

func TestResellerMultiNodeSyncHardening(t *testing.T) {
	db := setupResellerTestDB(t)
	svc := NewResellerServiceWithDB(db)
	rt := &fakeRuntimeAdapter{running: true, applySeq: 10, completedSeq: 10}
	svc.SetRuntimeAdapter(rt)

	node2 := 2
	node3 := 3
	inbNode2 := seedMultiNodeInbound(t, svc, "in-node-2", 4442, &node2)
	inbNode3 := seedMultiNodeInbound(t, svc, "in-node-3", 4443, &node3)

	adminMeta := AuditMeta{ActorType: ActorAdmin, ActorID: 1}
	r, err := svc.CreateReseller(ResellerCreateInput{
		Username:           "mn_reseller",
		Password:           "StrongPass!123",
		AllowedInbounds:    []int{1, inbNode2, inbNode3},
		BaseClientFeeCents: 100,
	}, adminMeta)
	if err != nil {
		t.Fatalf("create reseller: %v", err)
	}
	if _, err := svc.AdjustBalance(r.Id, BalanceAdjustmentInput{DeltaCents: 1000, Kind: LedgerKindTopup, Description: "seed"}, adminMeta); err != nil {
		t.Fatalf("topup: %v", err)
	}
	rMeta := AuditMeta{ActorType: ActorReseller, ActorID: r.Id}
	ctx := context.Background()

	// 1. Local-only operation reaches synced immediately when Xray is running and needRestart=false.
	svc.SetClientProvisioner(&stubProvisioner{
		createFn: func(_ context.Context, p *ClientCreatePayload) (bool, *ClientNodeApplyResponse, error) {
			seedMultiNodeClientRow(t, svc, p.Client.Email, p.InboundIds)
			return false, nil, nil
		},
	})
	localRes, err := svc.CreateClient(ctx, r.Id, ResellerCreateClientInput{
		Email: "local-ok@mn", InboundIDs: []int{1}, QuotaGB: 1, Months: 1, IdempotencyKey: "mn-1",
	}, rMeta)
	if err != nil {
		t.Fatalf("local-only create: %v", err)
	}
	if localRes.RuntimeSync != RuntimeSyncSynced || localRes.Operation.Status != OpStatusCompleted {
		t.Fatalf("1. expected local-only synced/completed, got %s/%s", localRes.RuntimeSync, localRes.Operation.Status)
	}
	if lt := targetByNode(localRes.Operation.Targets, TargetKindLocal, 0); lt == nil || lt.State != RuntimeSyncSynced {
		t.Fatalf("1. expected local target synced, got %+v", localRes.Operation.Targets)
	}

	// 2. Remote node offline / queued push: needRestart=false, err=nil MUST remain queued (NOT synced!).
	svc.SetClientProvisioner(&stubProvisioner{
		createFn: func(_ context.Context, p *ClientCreatePayload) (bool, *ClientNodeApplyResponse, error) {
			seedMultiNodeClientRow(t, svc, p.Client.Email, p.InboundIds)
			return false, &ClientNodeApplyResponse{
				NodePending: true,
				NodeResults: []ClientNodeApplyOutcome{{NodeID: node2, Status: "pending", Reason: "deferred"}},
			}, nil
		},
	})
	offRes, err := svc.CreateClient(ctx, r.Id, ResellerCreateClientInput{
		Email: "node-offline@mn", InboundIDs: []int{inbNode2}, QuotaGB: 1, Months: 1, IdempotencyKey: "mn-2",
	}, rMeta)
	if err != nil {
		t.Fatalf("node-offline create: %v", err)
	}
	if offRes.RuntimeSync != RuntimeSyncQueued || offRes.Operation.Status != OpStatusPendingSync {
		t.Fatalf("2. expected offline remote node queued/pending_sync, got %s/%s", offRes.RuntimeSync, offRes.Operation.Status)
	}

	// 3. Local Xray reload succeeds while remote push is pending: overall MUST remain queued/pending_sync!
	rt.mu.Lock()
	rt.pendingRestart = false
	rt.completedSeq = 99
	rt.mu.Unlock()
	rt.setNodeState(node2, RuntimeSyncQueued, "still offline")
	recOff, err := svc.ReconcileOperation(r.Id, offRes.Operation.Id, rMeta)
	if err != nil {
		t.Fatalf("3. reconcile offline: %v", err)
	}
	if recOff.RuntimeState != RuntimeSyncQueued || recOff.Status != OpStatusPendingSync {
		t.Fatalf("3. local reload MUST NOT mark pending remote node synced, got %+v", recOff)
	}

	// 4. Remote push fails: operation MUST NOT become synced after a local reload.
	svc.SetClientProvisioner(&stubProvisioner{
		createFn: func(_ context.Context, p *ClientCreatePayload) (bool, *ClientNodeApplyResponse, error) {
			seedMultiNodeClientRow(t, svc, p.Client.Email, p.InboundIds)
			return false, &ClientNodeApplyResponse{
				NodeResults: []ClientNodeApplyOutcome{
					{NodeID: node2, Status: "failed", Reason: "push_failed"},
				},
			}, errors.New("node-2 connection refused")
		},
	})
	failNodeRes, err := svc.CreateClient(ctx, r.Id, ResellerCreateClientInput{
		Email: "node-fail@mn", InboundIDs: []int{1, inbNode2}, QuotaGB: 1, Months: 1, IdempotencyKey: "mn-4",
	}, rMeta)
	if err == nil {
		t.Fatalf("4. expected remote push failure error")
	}
	if failNodeRes.RuntimeSync != RuntimeSyncFailed || failNodeRes.Operation.Status != OpStatusPendingSync {
		t.Fatalf("4. expected failed/pending_sync, got %s/%s", failNodeRes.RuntimeSync, failNodeRes.Operation.Status)
	}
	// Advance local Xray sequence even further; node#2 failure MUST remain failed!
	rt.mu.Lock()
	rt.completedSeq = 150
	rt.mu.Unlock()
	rt.setNodeState(node2, RuntimeSyncFailed, "push_failed")
	recFail, err := svc.ReconcileOperation(r.Id, failNodeRes.Operation.Id, rMeta)
	if err != nil {
		t.Fatalf("4. reconcile failed node: %v", err)
	}
	if recFail.RuntimeState != RuntimeSyncFailed || recFail.Status != OpStatusPendingSync {
		t.Fatalf("4. local reload erased remote failure: %+v", recFail)
	}
	if nt := targetByNode(recFail.Targets, TargetKindNode, node2); nt == nil || nt.State != RuntimeSyncFailed {
		t.Fatalf("4. node#2 must remain failed, got %+v", recFail.Targets)
	}
	if lt := targetByNode(recFail.Targets, TargetKindLocal, 0); lt == nil || lt.State != RuntimeSyncSynced {
		t.Fatalf("4. local target should be synced independently, got %+v", recFail.Targets)
	}

	// 5. Remote node later confirms success -> reconciliation completes the operation.
	rt.setNodeState(node2, RuntimeSyncSynced, "")
	recOK, err := svc.ReconcileOperation(r.Id, failNodeRes.Operation.Id, rMeta)
	if err != nil {
		t.Fatalf("5. reconcile confirmed node: %v", err)
	}
	if recOK.RuntimeState != RuntimeSyncSynced || recOK.Status != OpStatusCompleted {
		t.Fatalf("5. expected synced/completed once remote confirms, got %+v", recOK)
	}

	// 6. Multiple target nodes: one success (node2=applied) and one failure (node3=failed) MUST NOT produce overall synced.
	svc.SetClientProvisioner(&stubProvisioner{
		createFn: func(_ context.Context, p *ClientCreatePayload) (bool, *ClientNodeApplyResponse, error) {
			seedMultiNodeClientRow(t, svc, p.Client.Email, p.InboundIds)
			return false, &ClientNodeApplyResponse{
				NodeResults: []ClientNodeApplyOutcome{
					{NodeID: node2, Status: "applied", Reason: ""},
					{NodeID: node3, Status: "failed", Reason: "timeout"},
				},
			}, errors.New("node-3 timeout")
		},
	})
	mixRes, err := svc.CreateClient(ctx, r.Id, ResellerCreateClientInput{
		Email: "node-mixed@mn", InboundIDs: []int{inbNode2, inbNode3}, QuotaGB: 1, Months: 1, IdempotencyKey: "mn-6",
	}, rMeta)
	if err == nil {
		t.Fatalf("6. expected partial node failure error")
	}
	if mixRes.RuntimeSync == RuntimeSyncSynced || mixRes.RuntimeSync != RuntimeSyncFailed || mixRes.Operation.Status != OpStatusPendingSync {
		t.Fatalf("6. mixed node outcome must be failed/pending_sync, got %s/%s", mixRes.RuntimeSync, mixRes.Operation.Status)
	}
	if n2 := targetByNode(mixRes.Operation.Targets, TargetKindNode, node2); n2 == nil || n2.State != RuntimeSyncSynced {
		t.Fatalf("6. node#2 should be synced, got %+v", mixRes.Operation.Targets)
	}
	if n3 := targetByNode(mixRes.Operation.Targets, TargetKindNode, node3); n3 == nil || n3.State != RuntimeSyncFailed {
		t.Fatalf("6. node#3 should be failed, got %+v", mixRes.Operation.Targets)
	}

	// 7. Repeated reconciliation does not duplicate financial entries or client provisioning.
	var ledgerBefore, clientsBefore int64
	db.Model(&model.ResellerLedger{}).Where("reseller_id = ?", r.Id).Count(&ledgerBefore)
	db.Model(&model.ClientRecord{}).Count(&clientsBefore)
	for range 3 {
		if _, err := svc.ReconcileOperation(r.Id, failNodeRes.Operation.Id, rMeta); err != nil {
			t.Fatalf("7. repeated reconcile failed: %v", err)
		}
	}
	var ledgerAfter, clientsAfter int64
	db.Model(&model.ResellerLedger{}).Where("reseller_id = ?", r.Id).Count(&ledgerAfter)
	db.Model(&model.ClientRecord{}).Count(&clientsAfter)
	if ledgerBefore != ledgerAfter || clientsBefore != clientsAfter {
		t.Fatalf("7. repeated reconcile mutated ledger (%d->%d) or clients (%d->%d)", ledgerBefore, ledgerAfter, clientsBefore, clientsAfter)
	}

	// 8. Concurrent reconciliation does not corrupt operation state.
	rt.setNodeState(node3, RuntimeSyncSynced, "")
	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := svc.ReconcileOperation(r.Id, mixRes.Operation.Id, rMeta)
			if e != nil {
				errCh <- e
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatalf("8. concurrent reconcile error: %v", e)
	}
	var finalOp model.ResellerOperation
	if err := db.First(&finalOp, mixRes.Operation.Id).Error; err != nil {
		t.Fatalf("8. load final op: %v", err)
	}
	if finalOp.RuntimeState != RuntimeSyncSynced || finalOp.Status != OpStatusCompleted {
		t.Fatalf("8. expected final op synced/completed, got %+v", finalOp)
	}
	var targetCount int64
	db.Model(&model.ResellerOperationTarget{}).Where("operation_id = ?", mixRes.Operation.Id).Count(&targetCount)
	if targetCount != 2 {
		t.Fatalf("8. expected exactly 2 persisted targets (no duplicates), got %d", targetCount)
	}
}
