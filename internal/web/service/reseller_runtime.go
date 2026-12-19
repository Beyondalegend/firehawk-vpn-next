package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

const (
	OpTypeClientCreate  = "client_create"
	OpTypeClientUpdate  = "client_update"
	OpTypeClientRenew   = "client_renew"
	OpTypeClientSuspend = "client_suspend"
	OpTypeClientRestore = "client_restore"
	OpTypeClientDelete  = "client_delete"

	FinStateNone      = "none"
	FinStateReserved  = "reserved"
	FinStateCommitted = "committed"
	FinStateRefunded  = "refunded"

	DBStatePending   = "pending"
	DBStateSucceeded = "succeeded"
	DBStateFailed    = "failed"

	RuntimeSyncPending     = "pending"
	RuntimeSyncNotRequired = "not_required"
	RuntimeSyncQueued      = "queued"
	RuntimeSyncApplying    = "applying"
	RuntimeSyncSynced      = "synced"
	RuntimeSyncFailed      = "failed"

	TargetKindLocal = "local"
	TargetKindNode  = "node"

	OpStatusReserved    = "reserved"
	OpStatusPendingSync = "pending_sync"
	OpStatusCompleted   = "completed"
	OpStatusFailed      = "failed"
	OpStatusRefunded    = "refunded"
)

var (
	ErrResellerOperationNotFound = errors.New("operation not found")
	ErrResellerIdempotencyClash  = errors.New("idempotency key already used by another operation")
)

// ResellerRuntimeAdapter exposes Xray lifecycle state without coupling reseller
// tests or authorization logic to global process state.
type ResellerRuntimeAdapter interface {
	IsRunning() bool
	HasPendingRestart() bool
	CurrentApplySeq() uint64
	LastCompletedSeq() uint64
	LastError() error
	SetToNeedRestart()
}

// ResellerNodeStatusProvider optionally supplies authoritative per-node
// confirmation for remote targets during reconciliation. Implementations must
// never return RuntimeSyncSynced without actual remote confirmation.
type ResellerNodeStatusProvider interface {
	NodeTargetState(nodeID int, op *model.ResellerOperation) (state string, reason string)
}

type defaultResellerRuntimeAdapter struct {
	xray XrayService
}

func (a *defaultResellerRuntimeAdapter) IsRunning() bool {
	return a.xray.IsXrayRunning()
}

func (a *defaultResellerRuntimeAdapter) HasPendingRestart() bool {
	return pendingXrayRestart.Load() != nil || isNeedXrayReconcile.Load()
}

func (a *defaultResellerRuntimeAdapter) CurrentApplySeq() uint64 {
	return xrayApplySeq.Load()
}

func (a *defaultResellerRuntimeAdapter) LastCompletedSeq() uint64 {
	return xrayLastCompletedSeq.Load()
}

func (a *defaultResellerRuntimeAdapter) LastError() error {
	return a.xray.GetXrayErr()
}

func (a *defaultResellerRuntimeAdapter) SetToNeedRestart() {
	a.xray.SetToNeedRestart()
}

// NodeTargetState checks NodeService without fabricating apply confirmation:
// a node being online/enabled does not prove a specific operation applied.
func (a *defaultResellerRuntimeAdapter) NodeTargetState(nodeID int, _ *model.ResellerOperation) (string, string) {
	var nodeSvc NodeService
	enabled, status, _, _, err := nodeSvc.NodeSyncState(nodeID)
	if err != nil {
		return RuntimeSyncFailed, err.Error()
	}
	if !enabled || status == "offline" {
		return RuntimeSyncQueued, "node offline or disabled"
	}
	return RuntimeSyncQueued, "awaiting authoritative node apply acknowledgement"
}

// ResellerClientProvisioner delegates client mutations to the authoritative
// ClientService + InboundService pipeline (with TrackNodeApplies enabled) so no
// second provisioning or node-dispatch engine exists.
type ResellerClientProvisioner interface {
	Create(ctx context.Context, payload *ClientCreatePayload) (needRestart bool, nodeReport *ClientNodeApplyResponse, err error)
	Update(email string, updated model.Client, limitHwid int, presentKeys []string) (needRestart bool, nodeReport *ClientNodeApplyResponse, err error)
	Delete(ctx context.Context, email string, keepTraffic bool) (needRestart bool, nodeReport *ClientNodeApplyResponse, err error)
}

type defaultResellerClientProvisioner struct {
	clientSvc  ClientService
	inboundSvc InboundService
}

func (p *defaultResellerClientProvisioner) Create(ctx context.Context, payload *ClientCreatePayload) (bool, *ClientNodeApplyResponse, error) {
	tracked := p.clientSvc.TrackNodeApplies()
	needRestart, err := tracked.CreateWithContext(ctx, &p.inboundSvc, payload)
	return needRestart, tracked.NodeApplyResponse(), err
}

func (p *defaultResellerClientProvisioner) Update(email string, updated model.Client, limitHwid int, presentKeys []string) (bool, *ClientNodeApplyResponse, error) {
	tracked := p.clientSvc.TrackNodeApplies()
	needRestart, err := tracked.UpdateByEmailClient(&p.inboundSvc, email, updated, limitHwid, presentKeys)
	return needRestart, tracked.NodeApplyResponse(), err
}

func (p *defaultResellerClientProvisioner) Delete(ctx context.Context, email string, keepTraffic bool) (bool, *ClientNodeApplyResponse, error) {
	tracked := p.clientSvc.TrackNodeApplies()
	needRestart, err := tracked.DeleteByEmailContext(ctx, &p.inboundSvc, email, keepTraffic)
	return needRestart, tracked.NodeApplyResponse(), err
}

func (s *ResellerService) runtime() ResellerRuntimeAdapter {
	if s.runtimeAdapter != nil {
		return s.runtimeAdapter
	}
	return &defaultResellerRuntimeAdapter{}
}

func (s *ResellerService) provisioner() ResellerClientProvisioner {
	if s.clientProvisioner != nil {
		return s.clientProvisioner
	}
	return &defaultResellerClientProvisioner{}
}

// SetRuntimeAdapter installs a custom runtime adapter (used in controlled tests).
func (s *ResellerService) SetRuntimeAdapter(adapter ResellerRuntimeAdapter) {
	s.runtimeAdapter = adapter
}

// SetClientProvisioner installs a custom client provisioner (used in unit tests).
func (s *ResellerService) SetClientProvisioner(p ResellerClientProvisioner) {
	s.clientProvisioner = p
}

// ResellerClientOpResult pairs the client snapshot (when present) with the
// four-stage persistent operation record and per-target sync outcomes.
type ResellerClientOpResult struct {
	Client      *ResellerClientView      `json:"client,omitempty"`
	Operation   *model.ResellerOperation `json:"operation"`
	RuntimeSync string                   `json:"runtimeSync"`
}

type opTargetSpec struct {
	Kind   string
	NodeID int
}

func (s *ResellerService) resolveTargetSpecsByInboundIDs(tx *gorm.DB, inboundIDs []int) []opTargetSpec {
	if len(inboundIDs) == 0 {
		return []opTargetSpec{{Kind: TargetKindLocal, NodeID: 0}}
	}
	var rows []struct {
		Id     int
		NodeID *int
	}
	if err := tx.Model(&model.Inbound{}).Select("id, node_id").Where("id IN ?", inboundIDs).Find(&rows).Error; err != nil || len(rows) == 0 {
		return []opTargetSpec{{Kind: TargetKindLocal, NodeID: 0}}
	}
	hasLocal := false
	nodeSeen := make(map[int]struct{})
	nodeIDs := make([]int, 0)
	for _, r := range rows {
		if r.NodeID == nil || *r.NodeID <= 0 {
			hasLocal = true
		} else if _, ok := nodeSeen[*r.NodeID]; !ok {
			nodeSeen[*r.NodeID] = struct{}{}
			nodeIDs = append(nodeIDs, *r.NodeID)
		}
	}
	slices.Sort(nodeIDs)
	specs := make([]opTargetSpec, 0, len(nodeIDs)+1)
	if hasLocal {
		specs = append(specs, opTargetSpec{Kind: TargetKindLocal, NodeID: 0})
	}
	for _, nid := range nodeIDs {
		specs = append(specs, opTargetSpec{Kind: TargetKindNode, NodeID: nid})
	}
	if len(specs) == 0 {
		return []opTargetSpec{{Kind: TargetKindLocal, NodeID: 0}}
	}
	return specs
}

func (s *ResellerService) resolveTargetSpecsByClientID(tx *gorm.DB, clientID int) []opTargetSpec {
	var inboundIDs []int
	_ = tx.Model(&model.ClientInbound{}).Where("client_id = ?", clientID).Pluck("inbound_id", &inboundIDs).Error
	return s.resolveTargetSpecsByInboundIDs(tx, inboundIDs)
}

func (s *ResellerService) nodeOutcomeMap(nodeReport *ClientNodeApplyResponse) map[int]ClientNodeApplyOutcome {
	out := make(map[int]ClientNodeApplyOutcome)
	if nodeReport == nil {
		return out
	}
	for _, nr := range nodeReport.NodeResults {
		out[nr.NodeID] = nr
	}
	return out
}

func aggregateTargetStates(targets []model.ResellerOperationTarget) (rtState, opStatus, errText string) {
	if len(targets) == 0 {
		return RuntimeSyncQueued, OpStatusPendingSync, ""
	}
	failedMsgs := make([]string, 0)
	hasApplying := false
	hasQueued := false
	hasPending := false
	syncedCount := 0
	for _, t := range targets {
		label := TargetKindLocal
		if t.TargetKind == TargetKindNode {
			label = fmt.Sprintf("node#%d", t.NodeId)
		}
		switch t.State {
		case RuntimeSyncFailed:
			msg := t.LastError
			if msg == "" {
				msg = "sync failed"
			}
			failedMsgs = append(failedMsgs, fmt.Sprintf("%s: %s", label, msg))
		case RuntimeSyncApplying:
			hasApplying = true
		case RuntimeSyncQueued:
			hasQueued = true
		case RuntimeSyncPending:
			hasPending = true
		case RuntimeSyncSynced:
			syncedCount++
		default:
			hasQueued = true
		}
	}
	if len(failedMsgs) > 0 {
		return RuntimeSyncFailed, OpStatusPendingSync, strings.Join(failedMsgs, "; ")
	}
	if hasApplying {
		return RuntimeSyncApplying, OpStatusPendingSync, ""
	}
	if hasQueued {
		return RuntimeSyncQueued, OpStatusPendingSync, ""
	}
	if hasPending {
		return RuntimeSyncPending, OpStatusPendingSync, ""
	}
	if syncedCount == len(targets) {
		return RuntimeSyncSynced, OpStatusCompleted, ""
	}
	return RuntimeSyncQueued, OpStatusPendingSync, ""
}

// buildOperationTargets evaluates local and each remote target independently so
// local Xray state never implies remote node confirmation.
func (s *ResellerService) buildOperationTargets(
	op *model.ResellerOperation,
	specs []opTargetSpec,
	needRestart bool,
	nodeReport *ClientNodeApplyResponse,
	opErr error,
) ([]model.ResellerOperationTarget, string, string, uint64, string) {
	rt := s.runtime()
	now := time.Now().UnixMilli()
	outcomes := s.nodeOutcomeMap(nodeReport)
	hasNodeTargets := false
	for _, sp := range specs {
		if sp.Kind == TargetKindNode {
			hasNodeTargets = true
			break
		}
	}
	// If nodeReport reported a node that was not in specs (e.g. dynamic fan-out), track it too.
	seenNodes := make(map[int]struct{})
	for _, sp := range specs {
		if sp.Kind == TargetKindNode {
			seenNodes[sp.NodeID] = struct{}{}
		}
	}
	if nodeReport != nil {
		for _, nr := range nodeReport.NodeResults {
			if _, ok := seenNodes[nr.NodeID]; !ok {
				seenNodes[nr.NodeID] = struct{}{}
				specs = append(specs, opTargetSpec{Kind: TargetKindNode, NodeID: nr.NodeID})
				hasNodeTargets = true
			}
		}
	}

	// Only attribute a generic opErr to local when there are no node outcomes already explaining it.
	nodeExplainsErr := false
	if opErr != nil && hasNodeTargets {
		for _, nr := range outcomes {
			if nr.Status == "failed" || nr.Status == "pending" {
				nodeExplainsErr = true
				break
			}
		}
	}

	targets := make([]model.ResellerOperationTarget, 0, len(specs))
	localTargetSeq := uint64(0)
	localRestartRequested := false

	for _, sp := range specs {
		t := model.ResellerOperationTarget{
			OperationId: op.Id,
			ResellerId:  op.ResellerId,
			TargetKind:  sp.Kind,
			NodeId:      sp.NodeID,
			Attempts:    1,
			UpdatedAt:   now,
		}
		if sp.Kind == TargetKindLocal {
			if opErr != nil && !nodeExplainsErr {
				t.State = RuntimeSyncFailed
				t.TargetXraySeq = rt.CurrentApplySeq()
				t.LastError = opErr.Error()
			} else if needRestart {
				if !localRestartRequested {
					localTargetSeq = rt.CurrentApplySeq()
					rt.SetToNeedRestart()
					localRestartRequested = true
				}
				t.State = RuntimeSyncQueued
				t.TargetXraySeq = localTargetSeq
			} else if rt.IsRunning() {
				t.State = RuntimeSyncSynced
				t.TargetXraySeq = rt.LastCompletedSeq()
				t.ConfirmedAt = now
			} else {
				if !localRestartRequested {
					localTargetSeq = rt.CurrentApplySeq()
					rt.SetToNeedRestart()
					localRestartRequested = true
				}
				t.State = RuntimeSyncQueued
				t.TargetXraySeq = localTargetSeq
			}
		} else {
			outcome, ok := outcomes[sp.NodeID]
			switch {
			case ok && outcome.Status == "applied":
				t.State = RuntimeSyncSynced
				t.ConfirmedAt = now
			case ok && outcome.Status == "failed":
				t.State = RuntimeSyncFailed
				t.LastError = outcome.Reason
				if t.LastError == "" && opErr != nil {
					t.LastError = opErr.Error()
				}
			case ok && outcome.Status == "pending":
				t.State = RuntimeSyncQueued
				t.LastError = outcome.Reason
				if t.LastError == "" {
					t.LastError = "node push queued"
				}
			case opErr != nil:
				t.State = RuntimeSyncFailed
				t.LastError = opErr.Error()
			default:
				// No authoritative apply outcome was returned for this remote node.
				t.State = RuntimeSyncQueued
				t.LastError = "awaiting authoritative node apply acknowledgement"
			}
		}
		targets = append(targets, t)
	}
	rtState, opStatus, errText := aggregateTargetStates(targets)
	return targets, rtState, opStatus, localTargetSeq, errText
}

func (s *ResellerService) saveOperationTargetsTx(tx *gorm.DB, targets []model.ResellerOperationTarget) error {
	for i := range targets {
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "operation_id"}, {Name: "target_kind"}, {Name: "node_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"state", "target_xray_seq", "attempts", "last_error", "confirmed_at", "updated_at"}),
		}).Create(&targets[i]).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s *ResellerService) scopedIdempotencyKey(resellerID int, raw string) (*string, error) {
	key := strings.TrimSpace(raw)
	if key == "" {
		return nil, nil
	}
	if len(key) > 128 {
		return nil, ErrInvalidInput
	}
	scoped := fmt.Sprintf("r:%d:%s", resellerID, key)
	return &scoped, nil
}

const thirtyDaysMs = int64(30 * 24 * time.Hour / time.Millisecond)

func billableMonthsForExpiry(nowMs, expiryMs int64) (int, error) {
	if expiryMs <= nowMs {
		return 0, ErrInvalidInput
	}
	diff := expiryMs - nowMs
	months := (diff + thirtyDaysMs - 1) / thirtyDaysMs
	if months <= 0 || months > 1200 {
		return 0, ErrInvalidInput
	}
	return int(months), nil
}

func (s *ResellerService) findClientRecordByEmailLower(tx *gorm.DB, email string) (*model.ClientRecord, bool, error) {
	var rec model.ClientRecord
	err := tx.Where("LOWER(email) = LOWER(?)", email).First(&rec).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return &rec, true, nil
}

func (s *ResellerService) readClientUsedBytes(tx *gorm.DB, email string) int64 {
	var globalUsed int64
	_ = tx.Raw(`SELECT COALESCE(SUM(COALESCE(up, 0) + COALESCE(down, 0)), 0) FROM client_global_traffics WHERE email = ?`, email).Scan(&globalUsed).Error
	var localUsed int64
	_ = tx.Raw(`SELECT COALESCE(up, 0) + COALESCE(down, 0) FROM client_traffics WHERE email = ?`, email).Scan(&localUsed).Error
	if localUsed > globalUsed {
		return localUsed
	}
	return globalUsed
}

func (s *ResellerService) refundOperationTx(tx *gorm.DB, op *model.ResellerOperation, reason string, meta AuditMeta) error {
	if op.FinancialState != FinStateReserved || op.CostCents <= 0 {
		return nil
	}
	refundKey := fmt.Sprintf("op:%d:refund", op.Id)
	entry, err := s.adjustBalanceTx(tx, op.ResellerId, BalanceAdjustmentInput{
		DeltaCents:     op.CostCents,
		Kind:           LedgerKindRefund,
		RefType:        "operation",
		RefID:          fmt.Sprint(op.Id),
		IdempotencyKey: refundKey,
		Description:    fmt.Sprintf("Refund failed %s (%s)", op.OpType, reason),
	}, meta)
	if err != nil {
		return err
	}
	op.LedgerRefundId = entry.Id
	op.FinancialState = FinStateRefunded
	return nil
}

// CreateClient reserves balance, validates reseller limits, delegates provisioning
// to the trusted ClientService pipeline, and records honest per-target sync state.
func (s *ResellerService) CreateClient(ctx context.Context, resellerID int, in ResellerCreateClientInput, meta AuditMeta) (*ResellerClientOpResult, error) {
	email := strings.TrimSpace(in.Email)
	if email == "" || validateClientEmail(email) != nil {
		return nil, ErrInvalidInput
	}
	if in.QuotaGB < 0 || in.Months < 0 || in.ExpiryTime < 0 || len(in.InboundIDs) == 0 {
		return nil, ErrInvalidInput
	}
	if in.Months > 1200 {
		return nil, ErrInvalidInput
	}
	inboundIDs := uniqueInts(in.InboundIDs)
	idemKey, err := s.scopedIdempotencyKey(resellerID, in.IdempotencyKey)
	if err != nil {
		return nil, err
	}

	if idemKey != nil {
		var existingOp model.ResellerOperation
		if err := s.db().Where("idempotency_key = ?", *idemKey).First(&existingOp).Error; err == nil {
			if existingOp.ResellerId != resellerID || existingOp.OpType != OpTypeClientCreate {
				return nil, ErrResellerIdempotencyClash
			}
			_ = s.db().Where("operation_id = ?", existingOp.Id).Order("target_kind ASC, node_id ASC").Find(&existingOp.Targets).Error
			var view *ResellerClientView
			if existingOp.ClientId > 0 {
				view, _ = s.GetClient(resellerID, existingOp.ClientId)
			}
			return &ResellerClientOpResult{Client: view, Operation: &existingOp, RuntimeSync: existingOp.RuntimeState}, nil
		}
	}

	var op model.ResellerOperation
	var targetSpecs []opTargetSpec
	enable := true
	if in.Enable != nil {
		enable = *in.Enable
	}
	nowMs := time.Now().UnixMilli()
	expiry := in.ExpiryTime
	billableMonths := in.Months
	if expiry == 0 && in.Months > 0 {
		durMs, err := mulInt64Checked(int64(in.Months), thirtyDaysMs)
		if err != nil {
			return nil, err
		}
		expiry, err = addInt64Checked(nowMs, durMs)
		if err != nil {
			return nil, err
		}
	} else if expiry > 0 {
		derivedMonths, err := billableMonthsForExpiry(nowMs, expiry)
		if err != nil {
			return nil, err
		}
		if derivedMonths > billableMonths {
			billableMonths = derivedMonths
		}
	}
	quotaBytes, err := mulInt64Checked(in.QuotaGB, gbBytes)
	if err != nil {
		return nil, err
	}

	// Phase 1: Validate limits and reserve balance atomically.
	err = s.db().Transaction(func(tx *gorm.DB) error {
		var r model.Reseller
		if err := tx.First(&r, resellerID).Error; err != nil {
			return ErrResellerNotFound
		}
		if !r.Active {
			return ErrResellerSuspended
		}
		if r.ExpiryTime > 0 && r.ExpiryTime <= time.Now().UnixMilli() {
			return ErrResellerExpired
		}
		if r.MaxClients > 0 {
			var cur int64
			if err := tx.Model(&model.ResellerClient{}).Where("reseller_id = ?", resellerID).Count(&cur).Error; err != nil {
				return err
			}
			if cur >= int64(r.MaxClients) {
				return ErrClientLimitReached
			}
		}
		allowed := parseAllowedInbounds(r.AllowedInbounds)
		for _, inbID := range inboundIDs {
			if !slices.Contains(allowed, inbID) {
				return ErrInboundNotAllowed
			}
		}
		var existInboundCount int64
		if err := tx.Model(&model.Inbound{}).Where("id IN ?", inboundIDs).Count(&existInboundCount).Error; err != nil {
			return err
		}
		if existInboundCount != int64(len(inboundIDs)) {
			return ErrInboundNotAllowed
		}
		targetSpecs = s.resolveTargetSpecsByInboundIDs(tx, inboundIDs)
		if r.ExpiryTime > 0 && expiry > r.ExpiryTime {
			return ErrResellerExpired
		}
		if r.ExpiryTime > 0 && expiry == 0 {
			return ErrInvalidInput
		}
		if r.TotalQuotaBytes > 0 {
			used, _ := s.computeResellerTrafficUsed(tx, resellerID)
			if r.QuotaMode == ResellerQuotaModeAllocation {
				if in.QuotaGB == 0 {
					return ErrQuotaExceeded
				}
				var allocated int64
				_ = tx.Raw(`SELECT COALESCE(SUM(cr.total_gb), 0) FROM reseller_clients rc JOIN clients cr ON cr.id = rc.client_id WHERE rc.reseller_id = ?`, resellerID).Scan(&allocated)
				nextAllocated, err := addInt64Checked(allocated, quotaBytes)
				if err != nil || nextAllocated > r.TotalQuotaBytes {
					return ErrQuotaExceeded
				}
			} else if used+r.ArchivedUsedBytes >= r.TotalQuotaBytes {
				return ErrQuotaExceeded
			}
		}
		if _, exists, err := s.findClientRecordByEmailLower(tx, email); err != nil {
			return err
		} else if exists {
			return ErrClientEmailExists
		}

		cost, err := CalculateClientCostCentsChecked(&r, in.QuotaGB, billableMonths)
		if err != nil {
			return err
		}
		now := time.Now().UnixMilli()
		op = model.ResellerOperation{
			ResellerId:     resellerID,
			OpType:         OpTypeClientCreate,
			IdempotencyKey: idemKey,
			ClientEmail:    email,
			CostCents:      cost,
			FinancialState: FinStateNone,
			DBState:        DBStatePending,
			RuntimeState:   RuntimeSyncPending,
			Status:         OpStatusReserved,
			Attempts:       1,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if cost > 0 {
			op.FinancialState = FinStateReserved
		}
		if err := tx.Create(&op).Error; err != nil {
			return err
		}
		if cost > 0 {
			entry, err := s.adjustBalanceTx(tx, resellerID, BalanceAdjustmentInput{
				DeltaCents:     -cost,
				Kind:           LedgerKindClientCreate,
				RefType:        "operation",
				RefID:          fmt.Sprint(op.Id),
				IdempotencyKey: fmt.Sprintf("op:%d:reserve", op.Id),
				Description:    fmt.Sprintf("Reserve create client %s (%dGB, %dmo)", email, in.QuotaGB, in.Months),
			}, meta)
			if err != nil {
				return err
			}
			op.LedgerReserveId = entry.Id
			if err := tx.Model(&op).Update("ledger_reserve_id", entry.Id).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Phase 2: Provision via authoritative ClientService + InboundService pipeline.
	payload := &ClientCreatePayload{
		Client: model.Client{
			Email:      email,
			TotalGB:    quotaBytes,
			ExpiryTime: expiry,
			Enable:     enable,
			Comment:    strings.TrimSpace(in.Comment),
		},
		InboundIds: inboundIDs,
	}
	needRestart, nodeReport, provErr := s.provisioner().Create(ctx, payload)

	// Phase 3: Reconcile DB existence vs per-target runtime status & financial reservation.
	rec, exists, lookupErr := s.findClientRecordByEmailLower(s.db(), email)
	if lookupErr != nil {
		return nil, errors.Join(provErr, lookupErr)
	}
	if !exists {
		errText := "client provisioning failed"
		if provErr != nil {
			errText = provErr.Error()
		}
		_ = s.db().Transaction(func(tx *gorm.DB) error {
			if err := s.refundOperationTx(tx, &op, errText, meta); err != nil {
				return err
			}
			op.DBState = DBStateFailed
			op.RuntimeState = RuntimeSyncNotRequired
			op.Status = OpStatusRefunded
			if op.FinancialState == FinStateNone {
				op.Status = OpStatusFailed
			}
			op.LastError = errText
			op.UpdatedAt = time.Now().UnixMilli()
			if err := tx.Save(&op).Error; err != nil {
				return err
			}
			rid := resellerID
			return recordAuditTx(tx, meta, &rid, "client.create_failed", "operation", fmt.Sprint(op.Id), map[string]any{
				"email":    email,
				"refunded": op.FinancialState == FinStateRefunded,
				"error":    errText,
			})
		})
		if provErr != nil {
			return &ResellerClientOpResult{Operation: &op, RuntimeSync: op.RuntimeState}, provErr
		}
		return &ResellerClientOpResult{Operation: &op, RuntimeSync: op.RuntimeState}, errors.New(errText)
	}

	targets, rtState, opStatus, targetSeq, errText := s.buildOperationTargets(&op, targetSpecs, needRestart, nodeReport, provErr)
	now := time.Now().UnixMilli()
	var view *ResellerClientView
	linkErr := s.db().Transaction(func(tx *gorm.DB) error {
		lastSyncAt := int64(0)
		if rtState == RuntimeSyncSynced {
			lastSyncAt = now
		}
		rc := model.ResellerClient{
			ResellerId:    resellerID,
			ClientId:      rec.Id,
			SyncState:     rtState,
			LastSyncError: errText,
			LastSyncAt:    lastSyncAt,
			LastOpId:      op.Id,
			CreatedAt:     now,
		}
		if err := tx.Create(&rc).Error; err != nil {
			return err
		}
		if err := s.saveOperationTargetsTx(tx, targets); err != nil {
			return err
		}
		op.ClientId = rec.Id
		if op.FinancialState == FinStateReserved {
			op.FinancialState = FinStateCommitted
		}
		op.DBState = DBStateSucceeded
		op.RuntimeState = rtState
		op.Status = opStatus
		op.TargetXraySeq = targetSeq
		op.LastError = errText
		op.Targets = targets
		op.UpdatedAt = now
		if err := tx.Save(&op).Error; err != nil {
			return err
		}
		rid := resellerID
		if err := recordAuditTx(tx, meta, &rid, "client.create", "client", fmt.Sprint(rec.Id), map[string]any{
			"email":       rec.Email,
			"quotaGB":     in.QuotaGB,
			"months":      in.Months,
			"costCents":   op.CostCents,
			"runtimeSync": rtState,
			"opId":        op.Id,
			"targetCount": len(targets),
		}); err != nil {
			return err
		}
		var err error
		view, err = s.loadClientView(tx, rc)
		return err
	})
	if linkErr != nil {
		_, _, delErr := s.provisioner().Delete(ctx, rec.Email, false)
		_ = s.db().Transaction(func(tx *gorm.DB) error {
			if delErr == nil {
				_ = s.refundOperationTx(tx, &op, "ownership link failed; client rolled back", meta)
				op.Status = OpStatusRefunded
				if op.FinancialState == FinStateNone {
					op.Status = OpStatusFailed
				}
			} else {
				op.Status = OpStatusFailed
			}
			op.DBState = DBStateFailed
			op.RuntimeState = RuntimeSyncFailed
			op.LastError = errors.Join(linkErr, delErr).Error()
			op.UpdatedAt = time.Now().UnixMilli()
			return tx.Save(&op).Error
		})
		return &ResellerClientOpResult{Operation: &op, RuntimeSync: op.RuntimeState}, errors.Join(linkErr, delErr)
	}
	return &ResellerClientOpResult{Client: view, Operation: &op, RuntimeSync: rtState}, provErr
}

// UpdateClient updates, suspends, or restores an owned client via ClientService.
func (s *ResellerService) UpdateClient(ctx context.Context, resellerID, clientID int, in ResellerUpdateClientInput, opType string, meta AuditMeta) (*ResellerClientOpResult, error) {
	if opType == "" {
		opType = OpTypeClientUpdate
	}
	var rc model.ResellerClient
	var cr model.ClientRecord
	var r model.Reseller
	var targetSpecs []opTargetSpec
	err := s.db().Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("reseller_id = ? AND client_id = ?", resellerID, clientID).First(&rc).Error; err != nil {
			return ErrResellerClientFound
		}
		if err := tx.First(&cr, clientID).Error; err != nil {
			return ErrResellerClientFound
		}
		if err := tx.First(&r, resellerID).Error; err != nil {
			return ErrResellerNotFound
		}
		if !r.Active {
			return ErrResellerSuspended
		}
		if r.ExpiryTime > 0 && r.ExpiryTime <= time.Now().UnixMilli() {
			return ErrResellerExpired
		}
		targetSpecs = s.resolveTargetSpecsByClientID(tx, clientID)
		if in.QuotaGB != nil {
			if *in.QuotaGB < 0 {
				return ErrInvalidInput
			}
			newBytes, err := mulInt64Checked(*in.QuotaGB, gbBytes)
			if err != nil {
				return err
			}
			// Quota increases (or changing finite -> unlimited 0) must go through paid RenewClient.
			if (cr.TotalGB > 0 && newBytes == 0) || (newBytes > cr.TotalGB) {
				return ErrInvalidInput
			}
		}
		if in.ExpiryTime != nil {
			if *in.ExpiryTime < 0 {
				return ErrInvalidInput
			}
			// Expiry extensions (or changing finite -> unlimited 0) must go through paid RenewClient.
			if (cr.ExpiryTime > 0 && *in.ExpiryTime == 0) || (cr.ExpiryTime > 0 && *in.ExpiryTime > cr.ExpiryTime) || (cr.ExpiryTime == 0 && *in.ExpiryTime > 0 && r.ExpiryTime > 0 && *in.ExpiryTime > r.ExpiryTime) {
				return ErrInvalidInput
			}
			if r.ExpiryTime > 0 && *in.ExpiryTime > r.ExpiryTime {
				return ErrResellerExpired
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	updated := cr.ToClient()
	present := make([]string, 0, 4)
	if in.QuotaGB != nil {
		updated.TotalGB = *in.QuotaGB * gbBytes
		present = append(present, "totalGB")
	}
	if in.ExpiryTime != nil {
		updated.ExpiryTime = *in.ExpiryTime
		present = append(present, "expiryTime")
	}
	if in.Enable != nil {
		updated.Enable = *in.Enable
		present = append(present, "enable")
	}
	if in.Comment != nil {
		updated.Comment = strings.TrimSpace(*in.Comment)
		present = append(present, "comment")
	}
	if len(present) == 0 {
		view, _ := s.loadClientView(s.db(), rc)
		return &ResellerClientOpResult{Client: view, RuntimeSync: rc.SyncState}, nil
	}

	now := time.Now().UnixMilli()
	op := model.ResellerOperation{
		ResellerId:     resellerID,
		OpType:         opType,
		ClientId:       cr.Id,
		ClientEmail:    cr.Email,
		FinancialState: FinStateNone,
		DBState:        DBStatePending,
		RuntimeState:   RuntimeSyncPending,
		Status:         OpStatusReserved,
		Attempts:       1,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := s.db().Create(&op).Error; err != nil {
		return nil, err
	}

	_ = ctx
	needRestart, nodeReport, provErr := s.provisioner().Update(cr.Email, *updated, cr.LimitHwid, present)
	targets, rtState, opStatus, targetSeq, errText := s.buildOperationTargets(&op, targetSpecs, needRestart, nodeReport, provErr)

	var after model.ClientRecord
	_ = s.db().First(&after, clientID).Error
	dbSucceeded := provErr == nil || after.UpdatedAt != cr.UpdatedAt

	var view *ResellerClientView
	_ = s.db().Transaction(func(tx *gorm.DB) error {
		if dbSucceeded {
			op.DBState = DBStateSucceeded
		} else {
			op.DBState = DBStateFailed
		}
		_ = s.saveOperationTargetsTx(tx, targets)
		op.RuntimeState = rtState
		op.Status = opStatus
		if !dbSucceeded && provErr != nil {
			op.Status = OpStatusFailed
		}
		op.TargetXraySeq = targetSeq
		op.LastError = errText
		op.Targets = targets
		op.UpdatedAt = time.Now().UnixMilli()
		if err := tx.Save(&op).Error; err != nil {
			return err
		}
		rcUpdates := map[string]any{
			"sync_state":      rtState,
			"last_sync_error": errText,
			"last_op_id":      op.Id,
		}
		if rtState == RuntimeSyncSynced {
			rcUpdates["last_sync_at"] = op.UpdatedAt
		}
		if err := tx.Model(&model.ResellerClient{}).Where("id = ?", rc.Id).Updates(rcUpdates).Error; err != nil {
			return err
		}
		rid := resellerID
		_ = recordAuditTx(tx, meta, &rid, "client."+strings.TrimPrefix(opType, "client_"), "client", fmt.Sprint(clientID), map[string]any{
			"runtimeSync": rtState,
			"opId":        op.Id,
			"fields":      present,
			"targetCount": len(targets),
		})
		_ = tx.First(&rc, rc.Id).Error
		view, _ = s.loadClientView(tx, rc)
		return nil
	})
	return &ResellerClientOpResult{Client: view, Operation: &op, RuntimeSync: rtState}, provErr
}

// RenewClient reserves credit atomically, extends expiry/quota via ClientService,
// and refunds only if the DB mutation did not apply.
func (s *ResellerService) RenewClient(ctx context.Context, resellerID, clientID int, addMonths int, addQuotaGB int64, idempotencyKey string, meta AuditMeta) (*ResellerClientOpResult, error) {
	if addMonths < 0 || addMonths > 1200 || addQuotaGB < 0 || (addMonths == 0 && addQuotaGB == 0) {
		return nil, ErrInvalidInput
	}
	idemKey, err := s.scopedIdempotencyKey(resellerID, idempotencyKey)
	if err != nil {
		return nil, err
	}
	if idemKey != nil {
		var existingOp model.ResellerOperation
		if err := s.db().Where("idempotency_key = ?", *idemKey).First(&existingOp).Error; err == nil {
			if existingOp.ResellerId != resellerID || existingOp.OpType != OpTypeClientRenew {
				return nil, ErrResellerIdempotencyClash
			}
			_ = s.db().Where("operation_id = ?", existingOp.Id).Order("target_kind ASC, node_id ASC").Find(&existingOp.Targets).Error
			view, _ := s.GetClient(resellerID, existingOp.ClientId)
			return &ResellerClientOpResult{Client: view, Operation: &existingOp, RuntimeSync: existingOp.RuntimeState}, nil
		}
	}

	var rc model.ResellerClient
	var cr model.ClientRecord
	var op model.ResellerOperation
	var targetSpecs []opTargetSpec
	var newExpiry int64
	var newQuota int64
	err = s.db().Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("reseller_id = ? AND client_id = ?", resellerID, clientID).First(&rc).Error; err != nil {
			return ErrResellerClientFound
		}
		if err := tx.First(&cr, clientID).Error; err != nil {
			return ErrResellerClientFound
		}
		var r model.Reseller
		if err := tx.First(&r, resellerID).Error; err != nil {
			return ErrResellerNotFound
		}
		if !r.Active {
			return ErrResellerSuspended
		}
		if r.ExpiryTime > 0 && r.ExpiryTime <= time.Now().UnixMilli() {
			return ErrResellerExpired
		}
		targetSpecs = s.resolveTargetSpecsByClientID(tx, clientID)
		addBytes, err := mulInt64Checked(addQuotaGB, gbBytes)
		if err != nil {
			return err
		}
		if r.TotalQuotaBytes > 0 {
			if r.QuotaMode == ResellerQuotaModeAllocation && addBytes > 0 {
				if cr.TotalGB == 0 {
					return ErrQuotaExceeded
				}
				var allocated int64
				_ = tx.Raw(`SELECT COALESCE(SUM(cr2.total_gb), 0) FROM reseller_clients rc2 JOIN clients cr2 ON cr2.id = rc2.client_id WHERE rc2.reseller_id = ?`, resellerID).Scan(&allocated)
				nextAllocated, err := addInt64Checked(allocated, addBytes)
				if err != nil || nextAllocated > r.TotalQuotaBytes {
					return ErrQuotaExceeded
				}
			} else if r.QuotaMode != ResellerQuotaModeAllocation {
				used, _ := s.computeResellerTrafficUsed(tx, resellerID)
				if used+r.ArchivedUsedBytes >= r.TotalQuotaBytes {
					return ErrQuotaExceeded
				}
			}
		}
		now := time.Now().UnixMilli()
		baseExpiry := cr.ExpiryTime
		if baseExpiry < now {
			baseExpiry = now
		}
		newExpiry = cr.ExpiryTime
		if addMonths > 0 {
			durMs, err := mulInt64Checked(int64(addMonths), thirtyDaysMs)
			if err != nil {
				return err
			}
			newExpiry, err = addInt64Checked(baseExpiry, durMs)
			if err != nil {
				return err
			}
		}
		if r.ExpiryTime > 0 && newExpiry > r.ExpiryTime {
			return ErrResellerExpired
		}
		newQuota, err = addInt64Checked(cr.TotalGB, addBytes)
		if err != nil {
			return err
		}
		gbCost, err := mulInt64Checked(addQuotaGB, r.PricePerGBCents)
		if err != nil {
			return err
		}
		monthCost, err := mulInt64Checked(int64(addMonths), r.PricePerMonthCents)
		if err != nil {
			return err
		}
		cost, err := addInt64Checked(gbCost, monthCost)
		if err != nil {
			return err
		}
		op = model.ResellerOperation{
			ResellerId:     resellerID,
			OpType:         OpTypeClientRenew,
			IdempotencyKey: idemKey,
			ClientId:       cr.Id,
			ClientEmail:    cr.Email,
			CostCents:      cost,
			FinancialState: FinStateNone,
			DBState:        DBStatePending,
			RuntimeState:   RuntimeSyncPending,
			Status:         OpStatusReserved,
			Attempts:       1,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if cost > 0 {
			op.FinancialState = FinStateReserved
		}
		if err := tx.Create(&op).Error; err != nil {
			return err
		}
		if cost > 0 {
			entry, err := s.adjustBalanceTx(tx, resellerID, BalanceAdjustmentInput{
				DeltaCents:     -cost,
				Kind:           LedgerKindClientRenew,
				RefType:        "operation",
				RefID:          fmt.Sprint(op.Id),
				IdempotencyKey: fmt.Sprintf("op:%d:reserve", op.Id),
				Description:    fmt.Sprintf("Reserve renew %s (+%dGB, +%dmo)", cr.Email, addQuotaGB, addMonths),
			}, meta)
			if err != nil {
				return err
			}
			op.LedgerReserveId = entry.Id
			if err := tx.Model(&op).Update("ledger_reserve_id", entry.Id).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	_ = ctx
	updated := cr.ToClient()
	updated.ExpiryTime = newExpiry
	updated.TotalGB = newQuota
	updated.Enable = true
	needRestart, nodeReport, provErr := s.provisioner().Update(cr.Email, *updated, cr.LimitHwid, []string{"expiryTime", "totalGB", "enable"})

	var after model.ClientRecord
	_ = s.db().First(&after, clientID).Error
	dbApplied := after.ExpiryTime == newExpiry && after.TotalGB == newQuota

	var view *ResellerClientView
	if provErr != nil && !dbApplied {
		_ = s.db().Transaction(func(tx *gorm.DB) error {
			_ = s.refundOperationTx(tx, &op, provErr.Error(), meta)
			op.DBState = DBStateFailed
			op.RuntimeState = RuntimeSyncNotRequired
			op.Status = OpStatusRefunded
			if op.FinancialState == FinStateNone {
				op.Status = OpStatusFailed
			}
			op.LastError = provErr.Error()
			op.UpdatedAt = time.Now().UnixMilli()
			return tx.Save(&op).Error
		})
		return &ResellerClientOpResult{Operation: &op, RuntimeSync: op.RuntimeState}, provErr
	}

	targets, rtState, opStatus, targetSeq, errText := s.buildOperationTargets(&op, targetSpecs, needRestart, nodeReport, provErr)
	_ = s.db().Transaction(func(tx *gorm.DB) error {
		if op.FinancialState == FinStateReserved {
			op.FinancialState = FinStateCommitted
		}
		_ = s.saveOperationTargetsTx(tx, targets)
		op.DBState = DBStateSucceeded
		op.RuntimeState = rtState
		op.Status = opStatus
		op.TargetXraySeq = targetSeq
		op.LastError = errText
		op.Targets = targets
		op.UpdatedAt = time.Now().UnixMilli()
		if err := tx.Save(&op).Error; err != nil {
			return err
		}
		rcUpdates := map[string]any{
			"sync_state":      rtState,
			"last_sync_error": errText,
			"last_op_id":      op.Id,
		}
		if rtState == RuntimeSyncSynced {
			rcUpdates["last_sync_at"] = op.UpdatedAt
		}
		_ = tx.Model(&model.ResellerClient{}).Where("id = ?", rc.Id).Updates(rcUpdates).Error
		rid := resellerID
		_ = recordAuditTx(tx, meta, &rid, "client.renew", "client", fmt.Sprint(clientID), map[string]any{
			"addMonths":   addMonths,
			"addQuotaGB":  addQuotaGB,
			"costCents":   op.CostCents,
			"runtimeSync": rtState,
			"opId":        op.Id,
			"targetCount": len(targets),
		})
		_ = tx.First(&rc, rc.Id).Error
		view, _ = s.loadClientView(tx, rc)
		return nil
	})
	return &ResellerClientOpResult{Client: view, Operation: &op, RuntimeSync: rtState}, provErr
}

// DeleteClient removes an owned client via ClientService, archives traffic, and
// preserves the ownership record if deletion fails so retries remain safe.
func (s *ResellerService) DeleteClient(ctx context.Context, resellerID, clientID int, meta AuditMeta) (*ResellerClientOpResult, error) {
	var rc model.ResellerClient
	var cr model.ClientRecord
	var r model.Reseller
	if err := s.db().First(&r, resellerID).Error; err != nil {
		return nil, ErrResellerNotFound
	}
	if !r.Active {
		return nil, ErrResellerSuspended
	}
	if r.ExpiryTime > 0 && r.ExpiryTime <= time.Now().UnixMilli() {
		return nil, ErrResellerExpired
	}
	if err := s.db().Where("reseller_id = ? AND client_id = ?", resellerID, clientID).First(&rc).Error; err != nil {
		return nil, ErrResellerClientFound
	}
	if err := s.db().First(&cr, clientID).Error; err != nil {
		return nil, ErrResellerClientFound
	}
	targetSpecs := s.resolveTargetSpecsByClientID(s.db(), clientID)
	used := s.readClientUsedBytes(s.db(), cr.Email)
	now := time.Now().UnixMilli()
	op := model.ResellerOperation{
		ResellerId:     resellerID,
		OpType:         OpTypeClientDelete,
		ClientId:       cr.Id,
		ClientEmail:    cr.Email,
		FinancialState: FinStateNone,
		DBState:        DBStatePending,
		RuntimeState:   RuntimeSyncPending,
		Status:         OpStatusReserved,
		Attempts:       1,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := s.db().Create(&op).Error; err != nil {
		return nil, err
	}

	needRestart, nodeReport, provErr := s.provisioner().Delete(ctx, cr.Email, false)
	_, stillExists, _ := s.findClientRecordByEmailLower(s.db(), cr.Email)
	if stillExists {
		errText := "delete did not remove client"
		if provErr != nil {
			errText = provErr.Error()
		}
		op.DBState = DBStateFailed
		op.RuntimeState = RuntimeSyncFailed
		op.Status = OpStatusFailed
		op.LastError = errText
		op.UpdatedAt = time.Now().UnixMilli()
		_ = s.db().Save(&op).Error
		return &ResellerClientOpResult{Operation: &op, RuntimeSync: op.RuntimeState}, errors.New(errText)
	}

	targets, rtState, opStatus, targetSeq, errText := s.buildOperationTargets(&op, targetSpecs, needRestart, nodeReport, provErr)
	_ = s.db().Transaction(func(tx *gorm.DB) error {
		if used > 0 {
			_ = tx.Model(&model.Reseller{}).Where("id = ?", resellerID).Updates(map[string]any{
				"archived_used_bytes": gorm.Expr("archived_used_bytes + ?", used),
				"updated_at":          time.Now().UnixMilli(),
			}).Error
		}
		_ = tx.Where("reseller_id = ? AND client_id = ?", resellerID, clientID).Delete(&model.ResellerClient{}).Error
		_ = s.saveOperationTargetsTx(tx, targets)
		op.DBState = DBStateSucceeded
		op.RuntimeState = rtState
		op.Status = opStatus
		op.TargetXraySeq = targetSeq
		op.LastError = errText
		op.Targets = targets
		op.UpdatedAt = time.Now().UnixMilli()
		if err := tx.Save(&op).Error; err != nil {
			return err
		}
		rid := resellerID
		return recordAuditTx(tx, meta, &rid, "client.delete", "client", fmt.Sprint(clientID), map[string]any{
			"email":         cr.Email,
			"archivedBytes": used,
			"runtimeSync":   rtState,
			"opId":          op.Id,
			"targetCount":   len(targets),
		})
	})
	return &ResellerClientOpResult{Operation: &op, RuntimeSync: rtState}, provErr
}

func (s *ResellerService) ListOperations(resellerID, limit, offset int) ([]model.ResellerOperation, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	var rows []model.ResellerOperation
	if err := s.db().Where("reseller_id = ?", resellerID).Order("id DESC").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		ids := make([]int, len(rows))
		byID := make(map[int]*model.ResellerOperation, len(rows))
		for i := range rows {
			ids[i] = rows[i].Id
			byID[rows[i].Id] = &rows[i]
		}
		var targets []model.ResellerOperationTarget
		if err := s.db().Where("operation_id IN ?", ids).Order("target_kind ASC, node_id ASC").Find(&targets).Error; err == nil {
			for _, t := range targets {
				if op, ok := byID[t.OperationId]; ok {
					op.Targets = append(op.Targets, t)
				}
			}
		}
	}
	return rows, nil
}

// ReconcileOperation evaluates each target (local Xray and every remote node)
// independently inside a transaction. A local Xray reload can only confirm a
// local target and never clears or overwrites a pending or failed remote node.
func (s *ResellerService) ReconcileOperation(resellerID, opID int, meta AuditMeta) (*model.ResellerOperation, error) {
	var op model.ResellerOperation
	err := s.db().Transaction(func(tx *gorm.DB) error {
		q := tx.Where("id = ?", opID)
		if tx.Name() == database.DialectPostgres {
			q = q.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if resellerID > 0 {
			q = q.Where("reseller_id = ?", resellerID)
		}
		if err := q.First(&op).Error; err != nil {
			return ErrResellerOperationNotFound
		}
		var targets []model.ResellerOperationTarget
		if err := tx.Where("operation_id = ?", op.Id).Order("target_kind ASC, node_id ASC").Find(&targets).Error; err != nil {
			return err
		}
		if op.Status == OpStatusCompleted || op.Status == OpStatusRefunded {
			op.Targets = targets
			return nil
		}

		// Legacy single-row operations created before reseller_operation_targets existed:
		// treat as a single local target ONLY when the client has no remote node inbounds.
		if len(targets) == 0 {
			specs := []opTargetSpec{{Kind: TargetKindLocal, NodeID: 0}}
			if op.ClientId > 0 {
				specs = s.resolveTargetSpecsByClientID(tx, op.ClientId)
			}
			now := time.Now().UnixMilli()
			for _, sp := range specs {
				state := op.RuntimeState
				if sp.Kind == TargetKindNode && state == RuntimeSyncSynced {
					state = RuntimeSyncQueued
				}
				targets = append(targets, model.ResellerOperationTarget{
					OperationId:   op.Id,
					ResellerId:    op.ResellerId,
					TargetKind:    sp.Kind,
					NodeId:        sp.NodeID,
					State:         state,
					TargetXraySeq: op.TargetXraySeq,
					Attempts:      op.Attempts,
					LastError:     op.LastError,
					UpdatedAt:     now,
				})
			}
		}

		rt := s.runtime()
		nodeProvider, hasNodeProvider := rt.(ResellerNodeStatusProvider)
		now := time.Now().UnixMilli()
		op.Attempts++
		op.UpdatedAt = now

		for i := range targets {
			t := &targets[i]
			if t.State == RuntimeSyncSynced {
				continue
			}
			t.Attempts++
			t.UpdatedAt = now
			if t.TargetKind == TargetKindLocal {
				if lastErr := rt.LastError(); lastErr != nil {
					t.State = RuntimeSyncFailed
					t.LastError = lastErr.Error()
				} else if rt.IsRunning() && !rt.HasPendingRestart() && rt.LastCompletedSeq() > t.TargetXraySeq {
					t.State = RuntimeSyncSynced
					t.ConfirmedAt = now
					t.LastError = ""
				} else if rt.IsRunning() && t.State == RuntimeSyncFailed {
					t.TargetXraySeq = rt.CurrentApplySeq()
					rt.SetToNeedRestart()
					t.State = RuntimeSyncQueued
					t.LastError = ""
				}
			} else {
				// Remote node targets are never confirmed by local Xray reload sequences.
				if !hasNodeProvider {
					continue
				}
				state, reason := nodeProvider.NodeTargetState(t.NodeId, &op)
				switch state {
				case RuntimeSyncSynced:
					t.State = RuntimeSyncSynced
					t.ConfirmedAt = now
					t.LastError = ""
				case RuntimeSyncFailed:
					t.State = RuntimeSyncFailed
					t.LastError = reason
				case RuntimeSyncApplying:
					t.State = RuntimeSyncApplying
					t.LastError = reason
				default:
					t.State = RuntimeSyncQueued
					t.LastError = reason
				}
			}
		}

		rtState, opStatus, errText := aggregateTargetStates(targets)
		op.RuntimeState = rtState
		op.Status = opStatus
		op.LastError = errText
		op.Targets = targets

		if err := s.saveOperationTargetsTx(tx, targets); err != nil {
			return err
		}
		if err := tx.Save(&op).Error; err != nil {
			return err
		}
		if op.ClientId > 0 {
			updates := map[string]any{
				"sync_state":      op.RuntimeState,
				"last_sync_error": op.LastError,
				"last_op_id":      op.Id,
			}
			if op.RuntimeState == RuntimeSyncSynced {
				updates["last_sync_at"] = now
			}
			_ = tx.Model(&model.ResellerClient{}).
				Where("reseller_id = ? AND client_id = ?", op.ResellerId, op.ClientId).
				Updates(updates).Error
		}
		rid := op.ResellerId
		return recordAuditTx(tx, meta, &rid, "operation.reconcile", "operation", fmt.Sprint(op.Id), map[string]any{
			"runtimeSync": op.RuntimeState,
			"status":      op.Status,
			"attempts":    op.Attempts,
			"targetCount": len(targets),
		})
	})
	if err != nil {
		return nil, err
	}
	return &op, nil
}
