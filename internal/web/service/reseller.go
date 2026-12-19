package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/util/crypto"
)

const (
	ResellerQuotaModeUsage      = "usage"
	ResellerQuotaModeAllocation = "allocation"

	LedgerKindTopup        = "topup"
	LedgerKindClientCreate = "client_create"
	LedgerKindClientRenew  = "client_renew"
	LedgerKindQuotaAdd     = "quota_add"
	LedgerKindRefund       = "refund"
	LedgerKindAdjustment   = "adjustment"

	ActorAdmin    = "admin"
	ActorReseller = "reseller"
	ActorSystem   = "system"

	gbBytes = int64(1024 * 1024 * 1024)
)

var (
	ErrResellerNotFound    = errors.New("reseller not found")
	ErrResellerClientFound = errors.New("client not found")
	ErrResellerSuspended   = errors.New("reseller account is suspended")
	ErrResellerExpired     = errors.New("reseller account has expired")
	ErrResellerConflict    = errors.New("reseller username already exists")
	ErrClientEmailExists   = errors.New("client email already exists")
	ErrInsufficientBalance = errors.New("insufficient reseller balance")
	ErrClientLimitReached  = errors.New("reseller client limit reached")
	ErrQuotaExceeded       = errors.New("reseller traffic quota exceeded")
	ErrInboundNotAllowed   = errors.New("inbound is not allowed for this reseller")
	ErrInvalidCredentials  = errors.New("invalid credentials")
	ErrInvalidInput        = errors.New("invalid input")
)

type AuditMeta struct {
	ActorType string
	ActorID   int
	IP        string
	UserAgent string
}

type ResellerCreateInput struct {
	Username             string
	Password             string
	DisplayName          string
	TotalQuotaBytes      int64
	MaxClients           int
	ExpiryTime           int64
	AllowedInbounds      []int
	AutoSuspend          *bool
	QuotaMode            string
	AllowNegativeBalance bool
	CreditLimitCents     int64
	Currency             string
	PricePerGBCents      int64
	PricePerMonthCents   int64
	BaseClientFeeCents   int64
	Telegram             string
	Note                 string
}

type ResellerUpdateInput struct {
	DisplayName          *string
	TotalQuotaBytes      *int64
	MaxClients           *int
	ExpiryTime           *int64
	AllowedInbounds      *[]int
	AutoSuspend          *bool
	QuotaMode            *string
	AllowNegativeBalance *bool
	CreditLimitCents     *int64
	Currency             *string
	PricePerGBCents      *int64
	PricePerMonthCents   *int64
	BaseClientFeeCents   *int64
	Telegram             *string
	Note                 *string
}

type BalanceAdjustmentInput struct {
	DeltaCents     int64
	Kind           string
	RefType        string
	RefID          string
	IdempotencyKey string
	Description    string
}

type ResellerStats struct {
	TotalClients      int64  `json:"totalClients"`
	ActiveClients     int64  `json:"activeClients"`
	ExpiredClients    int64  `json:"expiredClients"`
	TrafficUsedBytes  int64  `json:"trafficUsedBytes"`
	ArchivedUsedBytes int64  `json:"archivedUsedBytes"`
	TotalQuotaBytes   int64  `json:"totalQuotaBytes"`
	BalanceCents      int64  `json:"balanceCents"`
	CreditLimitCents  int64  `json:"creditLimitCents"`
	Currency          string `json:"currency"`
	MaxClients        int    `json:"maxClients"`
	ExpiryTime        int64  `json:"expiryTime"`
}

type ResellerSummary struct {
	model.Reseller
	ClientCount      int64 `json:"clientCount"`
	TrafficUsedBytes int64 `json:"trafficUsedBytes"`
}

type ResellerClientView struct {
	ClientId      int    `json:"clientId"`
	Email         string `json:"email"`
	SubID         string `json:"subId"`
	UUID          string `json:"uuid"`
	Enable        bool   `json:"enable"`
	TotalGB       int64  `json:"totalGB"`
	ExpiryTime    int64  `json:"expiryTime"`
	InboundIds    []int  `json:"inboundIds"`
	UsedBytes     int64  `json:"usedBytes"`
	SyncState     string `json:"syncState"`
	LastSyncError string `json:"lastSyncError,omitempty"`
	LastSyncAt    int64  `json:"lastSyncAt"`
	LastOpId      int    `json:"lastOpId"`
	CreatedAt     int64  `json:"createdAt"`
}

type ResellerCreateClientInput struct {
	Email          string
	InboundIDs     []int
	QuotaGB        int64
	Months         int
	ExpiryTime     int64
	Enable         *bool
	Comment        string
	IdempotencyKey string
}

type ResellerUpdateClientInput struct {
	QuotaGB    *int64
	ExpiryTime *int64
	Enable     *bool
	Comment    *string
}

type AllowedInboundView struct {
	Id       int    `json:"id"`
	Remark   string `json:"remark"`
	Protocol string `json:"protocol"`
	Port     int    `json:"port"`
	Enable   bool   `json:"enable"`
}

type ResellerService struct {
	dbOverride        *gorm.DB
	runtimeAdapter    ResellerRuntimeAdapter
	clientProvisioner ResellerClientProvisioner
}

func NewResellerService() *ResellerService {
	return &ResellerService{}
}

// NewResellerServiceWithDB is used by tests to bind an isolated database instance.
func NewResellerServiceWithDB(db *gorm.DB) *ResellerService {
	return &ResellerService{dbOverride: db}
}

func (s *ResellerService) db() *gorm.DB {
	if s.dbOverride != nil {
		return s.dbOverride
	}
	return database.GetDB()
}

func sanitizeAuditDetails(details map[string]any) string {
	if len(details) == 0 {
		return "{}"
	}
	blocked := map[string]struct{}{
		"password": {}, "passwordhash": {}, "password_hash": {},
		"totpsecret": {}, "totp_secret": {}, "token": {},
		"secret": {}, "uuid": {}, "cookie": {}, "authorization": {},
	}
	clean := make(map[string]any, len(details))
	for k, v := range details {
		if _, isBlocked := blocked[strings.ToLower(strings.TrimSpace(k))]; isBlocked {
			continue
		}
		clean[k] = v
	}
	b, err := json.Marshal(clean)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func recordAuditTx(tx *gorm.DB, meta AuditMeta, resellerID *int, action, targetType, targetID string, details map[string]any) error {
	entry := model.ResellerAuditLog{
		ActorType:  meta.ActorType,
		ActorId:    meta.ActorID,
		ResellerId: resellerID,
		Action:     action,
		TargetType: targetType,
		TargetId:   targetID,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		DetailJSON: sanitizeAuditDetails(details),
		CreatedAt:  time.Now().UnixMilli(),
	}
	return tx.Create(&entry).Error
}

func encodeAllowedInbounds(ids []int) string {
	if len(ids) == 0 {
		return "[]"
	}
	seen := make(map[int]struct{}, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	slices.Sort(out)
	b, _ := json.Marshal(out)
	return string(b)
}

func parseAllowedInbounds(raw string) []int {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var ids []int
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil
	}
	return ids
}

func normalizeCurrency(cur string) string {
	cur = strings.ToUpper(strings.TrimSpace(cur))
	if cur == "" {
		return "USD"
	}
	if len(cur) > 8 {
		return cur[:8]
	}
	return cur
}

func normalizeQuotaMode(mode string) string {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == ResellerQuotaModeAllocation {
		return ResellerQuotaModeAllocation
	}
	return ResellerQuotaModeUsage
}

func minAllowedBalance(r *model.Reseller) int64 {
	if r.AllowNegativeBalance && r.CreditLimitCents > 0 {
		return -r.CreditLimitCents
	}
	return 0
}

// dummyBcryptHash is evaluated when an authentication lookup misses so unknown
// usernames take comparable time to wrong passwords.
const dummyBcryptHash = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"

func mulInt64Checked(a, b int64) (int64, error) {
	if a < 0 || b < 0 {
		return 0, ErrInvalidInput
	}
	if a == 0 || b == 0 {
		return 0, nil
	}
	if a > math.MaxInt64/b {
		return 0, ErrInvalidInput
	}
	return a * b, nil
}

func addInt64Checked(a, b int64) (int64, error) {
	if b > 0 && a > math.MaxInt64-b {
		return 0, ErrInvalidInput
	}
	if b < 0 && a < math.MinInt64-b {
		return 0, ErrInvalidInput
	}
	return a + b, nil
}

// CalculateClientCostCentsChecked computes pricing strictly server-side in integer
// minor units and fails closed on negative inputs or int64 overflow.
func CalculateClientCostCentsChecked(r *model.Reseller, quotaGB int64, months int) (int64, error) {
	if r == nil {
		return 0, nil
	}
	if quotaGB < 0 || months < 0 {
		return 0, ErrInvalidInput
	}
	var total int64
	if r.BaseClientFeeCents > 0 {
		var err error
		total, err = addInt64Checked(total, r.BaseClientFeeCents)
		if err != nil {
			return 0, err
		}
	}
	if r.PricePerGBCents > 0 && quotaGB > 0 {
		gbCost, err := mulInt64Checked(quotaGB, r.PricePerGBCents)
		if err != nil {
			return 0, err
		}
		total, err = addInt64Checked(total, gbCost)
		if err != nil {
			return 0, err
		}
	}
	if r.PricePerMonthCents > 0 && months > 0 {
		monthCost, err := mulInt64Checked(int64(months), r.PricePerMonthCents)
		if err != nil {
			return 0, err
		}
		total, err = addInt64Checked(total, monthCost)
		if err != nil {
			return 0, err
		}
	}
	return total, nil
}

// CalculateClientCostCents is kept for read-only helpers; mutating billing paths
// must use CalculateClientCostCentsChecked so overflow never silently becomes 0.
func CalculateClientCostCents(r *model.Reseller, quotaGB int64, months int) int64 {
	cost, err := CalculateClientCostCentsChecked(r, quotaGB, months)
	if err != nil {
		return 0
	}
	return cost
}

func (s *ResellerService) CreateReseller(in ResellerCreateInput, meta AuditMeta) (*model.Reseller, error) {
	username := strings.TrimSpace(in.Username)
	if username == "" || len(username) > 64 || len(in.Password) < 8 {
		return nil, ErrInvalidInput
	}
	if in.TotalQuotaBytes < 0 || in.MaxClients < 0 || in.CreditLimitCents < 0 ||
		in.PricePerGBCents < 0 || in.PricePerMonthCents < 0 || in.BaseClientFeeCents < 0 {
		return nil, ErrInvalidInput
	}
	hash, err := crypto.HashPasswordAsBcrypt(in.Password)
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	autoSuspend := true
	if in.AutoSuspend != nil {
		autoSuspend = *in.AutoSuspend
	}
	r := &model.Reseller{
		Username:             username,
		PasswordHash:         hash,
		DisplayName:          strings.TrimSpace(in.DisplayName),
		Active:               true,
		TotalQuotaBytes:      in.TotalQuotaBytes,
		MaxClients:           in.MaxClients,
		ExpiryTime:           in.ExpiryTime,
		AllowedInbounds:      encodeAllowedInbounds(in.AllowedInbounds),
		AutoSuspend:          autoSuspend,
		QuotaMode:            normalizeQuotaMode(in.QuotaMode),
		AllowNegativeBalance: in.AllowNegativeBalance,
		CreditLimitCents:     in.CreditLimitCents,
		Currency:             normalizeCurrency(in.Currency),
		PricePerGBCents:      in.PricePerGBCents,
		PricePerMonthCents:   in.PricePerMonthCents,
		BaseClientFeeCents:   in.BaseClientFeeCents,
		BrandingJSON:         "{}",
		Telegram:             strings.TrimSpace(in.Telegram),
		Note:                 strings.TrimSpace(in.Note),
		CreatedAt:            now,
		UpdatedAt:            now,
	}
	err = s.db().Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&model.Reseller{}).Where("username = ?", username).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return ErrResellerConflict
		}
		if err := tx.Create(r).Error; err != nil {
			return err
		}
		rid := r.Id
		return recordAuditTx(tx, meta, &rid, "reseller.create", "reseller", fmt.Sprint(r.Id), map[string]any{
			"username":   r.Username,
			"maxClients": r.MaxClients,
			"currency":   r.Currency,
		})
	})
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (s *ResellerService) Authenticate(username, password, ip, userAgent string) (*model.Reseller, error) {
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return nil, ErrInvalidCredentials
	}
	var r model.Reseller
	if err := s.db().Where("username = ?", username).First(&r).Error; err != nil {
		_ = crypto.CheckPasswordHash(dummyBcryptHash, password)
		return nil, ErrInvalidCredentials
	}
	meta := AuditMeta{ActorType: ActorReseller, ActorID: r.Id, IP: ip, UserAgent: userAgent}
	rid := r.Id
	if !crypto.CheckPasswordHash(r.PasswordHash, password) {
		_ = recordAuditTx(s.db(), meta, &rid, "reseller.login_failed", "reseller", fmt.Sprint(r.Id), map[string]any{
			"reason": "bad_password",
		})
		return nil, ErrInvalidCredentials
	}
	if !r.Active {
		_ = recordAuditTx(s.db(), meta, &rid, "reseller.login_failed", "reseller", fmt.Sprint(r.Id), map[string]any{
			"reason": "suspended",
		})
		return nil, ErrResellerSuspended
	}
	if r.ExpiryTime > 0 && r.ExpiryTime <= time.Now().UnixMilli() {
		_ = recordAuditTx(s.db(), meta, &rid, "reseller.login_failed", "reseller", fmt.Sprint(r.Id), map[string]any{
			"reason": "expired",
		})
		return nil, ErrResellerExpired
	}
	now := time.Now().UnixMilli()
	_ = s.db().Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.Reseller{}).Where("id = ?", r.Id).Updates(map[string]any{
			"last_login_at": now,
			"last_login_ip": ip,
			"updated_at":    now,
		}).Error; err != nil {
			return err
		}
		return recordAuditTx(tx, meta, &rid, "reseller.login", "reseller", fmt.Sprint(r.Id), nil)
	})
	r.LastLoginAt = now
	r.LastLoginIP = ip
	return &r, nil
}

func (s *ResellerService) GetReseller(id int) (*model.Reseller, error) {
	var r model.Reseller
	if err := s.db().First(&r, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrResellerNotFound
		}
		return nil, err
	}
	return &r, nil
}

func (s *ResellerService) ListResellers() ([]ResellerSummary, error) {
	var rows []model.Reseller
	if err := s.db().Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]ResellerSummary, 0, len(rows))
	for _, r := range rows {
		var count int64
		_ = s.db().Model(&model.ResellerClient{}).Where("reseller_id = ?", r.Id).Count(&count).Error
		used, _ := s.computeResellerTrafficUsed(s.db(), r.Id)
		out = append(out, ResellerSummary{
			Reseller:         r,
			ClientCount:      count,
			TrafficUsedBytes: used + r.ArchivedUsedBytes,
		})
	}
	return out, nil
}

func (s *ResellerService) UpdateReseller(id int, in ResellerUpdateInput, meta AuditMeta) (*model.Reseller, error) {
	var updated model.Reseller
	err := s.db().Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&updated, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrResellerNotFound
			}
			return err
		}
		updates := map[string]any{"updated_at": time.Now().UnixMilli()}
		if in.DisplayName != nil {
			updates["display_name"] = strings.TrimSpace(*in.DisplayName)
		}
		if in.TotalQuotaBytes != nil {
			if *in.TotalQuotaBytes < 0 {
				return ErrInvalidInput
			}
			updates["total_quota_bytes"] = *in.TotalQuotaBytes
		}
		if in.MaxClients != nil {
			if *in.MaxClients < 0 {
				return ErrInvalidInput
			}
			updates["max_clients"] = *in.MaxClients
		}
		if in.ExpiryTime != nil {
			updates["expiry_time"] = *in.ExpiryTime
		}
		if in.AllowedInbounds != nil {
			updates["allowed_inbounds"] = encodeAllowedInbounds(*in.AllowedInbounds)
		}
		if in.AutoSuspend != nil {
			updates["auto_suspend"] = *in.AutoSuspend
		}
		if in.QuotaMode != nil {
			updates["quota_mode"] = normalizeQuotaMode(*in.QuotaMode)
		}
		if in.AllowNegativeBalance != nil {
			updates["allow_negative_balance"] = *in.AllowNegativeBalance
		}
		if in.CreditLimitCents != nil {
			if *in.CreditLimitCents < 0 {
				return ErrInvalidInput
			}
			updates["credit_limit_cents"] = *in.CreditLimitCents
		}
		if in.Currency != nil {
			updates["currency"] = normalizeCurrency(*in.Currency)
		}
		if in.PricePerGBCents != nil {
			if *in.PricePerGBCents < 0 {
				return ErrInvalidInput
			}
			updates["price_per_gb_cents"] = *in.PricePerGBCents
		}
		if in.PricePerMonthCents != nil {
			if *in.PricePerMonthCents < 0 {
				return ErrInvalidInput
			}
			updates["price_per_month_cents"] = *in.PricePerMonthCents
		}
		if in.BaseClientFeeCents != nil {
			if *in.BaseClientFeeCents < 0 {
				return ErrInvalidInput
			}
			updates["base_client_fee_cents"] = *in.BaseClientFeeCents
		}
		if in.Telegram != nil {
			updates["telegram"] = strings.TrimSpace(*in.Telegram)
		}
		if in.Note != nil {
			updates["note"] = strings.TrimSpace(*in.Note)
		}
		if err := tx.Model(&model.Reseller{}).Where("id = ?", id).Updates(updates).Error; err != nil {
			return err
		}
		if err := tx.First(&updated, id).Error; err != nil {
			return err
		}
		rid := id
		return recordAuditTx(tx, meta, &rid, "reseller.update", "reseller", fmt.Sprint(id), updates)
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func (s *ResellerService) SuspendReseller(id int, reason string, meta AuditMeta) error {
	return s.db().Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.Reseller{}).Where("id = ?", id).Updates(map[string]any{
			"active":           false,
			"suspended_reason": strings.TrimSpace(reason),
			"login_epoch":      gorm.Expr("login_epoch + 1"),
			"updated_at":       time.Now().UnixMilli(),
		})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrResellerNotFound
		}
		rid := id
		return recordAuditTx(tx, meta, &rid, "reseller.suspend", "reseller", fmt.Sprint(id), map[string]any{
			"reason": strings.TrimSpace(reason),
		})
	})
}

func (s *ResellerService) RestoreReseller(id int, meta AuditMeta) error {
	return s.db().Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.Reseller{}).Where("id = ?", id).Updates(map[string]any{
			"active":           true,
			"suspended_reason": "",
			"updated_at":       time.Now().UnixMilli(),
		})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrResellerNotFound
		}
		rid := id
		return recordAuditTx(tx, meta, &rid, "reseller.restore", "reseller", fmt.Sprint(id), nil)
	})
}

func (s *ResellerService) ResetPassword(id int, newPassword string, meta AuditMeta) error {
	if len(newPassword) < 8 {
		return ErrInvalidInput
	}
	hash, err := crypto.HashPasswordAsBcrypt(newPassword)
	if err != nil {
		return err
	}
	return s.db().Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.Reseller{}).Where("id = ?", id).Updates(map[string]any{
			"password_hash": hash,
			"login_epoch":   gorm.Expr("login_epoch + 1"),
			"updated_at":    time.Now().UnixMilli(),
		})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrResellerNotFound
		}
		rid := id
		return recordAuditTx(tx, meta, &rid, "reseller.reset_password", "reseller", fmt.Sprint(id), nil)
	})
}

func (s *ResellerService) adjustBalanceTx(tx *gorm.DB, resellerID int, in BalanceAdjustmentInput, meta AuditMeta) (*model.ResellerLedger, error) {
	if in.DeltaCents == 0 {
		return nil, ErrInvalidInput
	}
	var idemPtr *string
	if key := strings.TrimSpace(in.IdempotencyKey); key != "" {
		idemPtr = &key
		var existing model.ResellerLedger
		if err := tx.Where("idempotency_key = ?", key).First(&existing).Error; err == nil {
			return &existing, nil
		}
	}
	var r model.Reseller
	q := tx
	if q.Name() == database.DialectPostgres {
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := q.First(&r, resellerID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrResellerNotFound
		}
		return nil, err
	}
	minBal := minAllowedBalance(&r)
	now := time.Now().UnixMilli()
	res := tx.Model(&model.Reseller{}).
		Where("id = ? AND balance_cents + ? >= ?", resellerID, in.DeltaCents, minBal).
		Updates(map[string]any{
			"balance_cents": gorm.Expr("balance_cents + ?", in.DeltaCents),
			"updated_at":    now,
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrInsufficientBalance
	}
	var after model.Reseller
	if err := tx.First(&after, resellerID).Error; err != nil {
		return nil, err
	}
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		if in.DeltaCents > 0 {
			kind = LedgerKindTopup
		} else {
			kind = LedgerKindAdjustment
		}
	}
	entry := &model.ResellerLedger{
		ResellerId:        resellerID,
		DeltaCents:        in.DeltaCents,
		BalanceAfterCents: after.BalanceCents,
		Currency:          after.Currency,
		Kind:              kind,
		RefType:           strings.TrimSpace(in.RefType),
		RefId:             strings.TrimSpace(in.RefID),
		IdempotencyKey:    idemPtr,
		ActorType:         meta.ActorType,
		ActorId:           meta.ActorID,
		Description:       strings.TrimSpace(in.Description),
		CreatedAt:         now,
	}
	if err := tx.Create(entry).Error; err != nil {
		return nil, err
	}
	rid := resellerID
	if err := recordAuditTx(tx, meta, &rid, "ledger."+kind, "ledger", fmt.Sprint(entry.Id), map[string]any{
		"deltaCents":        entry.DeltaCents,
		"balanceAfterCents": entry.BalanceAfterCents,
		"currency":          entry.Currency,
	}); err != nil {
		return nil, err
	}
	return entry, nil
}

func (s *ResellerService) AdjustBalance(resellerID int, in BalanceAdjustmentInput, meta AuditMeta) (*model.ResellerLedger, error) {
	var entry *model.ResellerLedger
	err := s.db().Transaction(func(tx *gorm.DB) error {
		var err error
		entry, err = s.adjustBalanceTx(tx, resellerID, in, meta)
		return err
	})
	return entry, err
}

func (s *ResellerService) ListLedger(resellerID int, limit, offset int) ([]model.ResellerLedger, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	var rows []model.ResellerLedger
	err := s.db().Where("reseller_id = ?", resellerID).Order("id DESC").Limit(limit).Offset(offset).Find(&rows).Error
	return rows, err
}

func (s *ResellerService) ListAuditLogs(resellerID int, limit, offset int) ([]model.ResellerAuditLog, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	var rows []model.ResellerAuditLog
	err := s.db().Where("reseller_id = ?", resellerID).Order("id DESC").Limit(limit).Offset(offset).Find(&rows).Error
	return rows, err
}

func (s *ResellerService) computeResellerTrafficUsed(tx *gorm.DB, resellerID int) (int64, error) {
	var emails []string
	if err := tx.Raw(`
		SELECT cr.email
		FROM reseller_clients rc
		JOIN clients cr ON cr.id = rc.client_id
		WHERE rc.reseller_id = ?`, resellerID).Scan(&emails).Error; err != nil {
		return 0, nil
	}
	var total int64
	for _, email := range emails {
		total += s.readClientUsedBytes(tx, email)
	}
	return total, nil
}

func (s *ResellerService) GetStats(resellerID int) (*ResellerStats, error) {
	r, err := s.GetReseller(resellerID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	var total, active, expired int64
	err = s.db().Table("reseller_clients rc").
		Joins("JOIN clients cr ON cr.id = rc.client_id").
		Where("rc.reseller_id = ?", resellerID).
		Count(&total).Error
	if err != nil {
		return nil, err
	}
	_ = s.db().Table("reseller_clients rc").
		Joins("JOIN clients cr ON cr.id = rc.client_id").
		Where("rc.reseller_id = ? AND cr.enable = ? AND (cr.expiry_time = 0 OR cr.expiry_time > ?)", resellerID, true, now).
		Count(&active).Error
	_ = s.db().Table("reseller_clients rc").
		Joins("JOIN clients cr ON cr.id = rc.client_id").
		Where("rc.reseller_id = ? AND cr.expiry_time > 0 AND cr.expiry_time <= ?", resellerID, now).
		Count(&expired).Error
	used, _ := s.computeResellerTrafficUsed(s.db(), resellerID)
	return &ResellerStats{
		TotalClients:      total,
		ActiveClients:     active,
		ExpiredClients:    expired,
		TrafficUsedBytes:  used + r.ArchivedUsedBytes,
		ArchivedUsedBytes: r.ArchivedUsedBytes,
		TotalQuotaBytes:   r.TotalQuotaBytes,
		BalanceCents:      r.BalanceCents,
		CreditLimitCents:  r.CreditLimitCents,
		Currency:          r.Currency,
		MaxClients:        r.MaxClients,
		ExpiryTime:        r.ExpiryTime,
	}, nil
}

func (s *ResellerService) ListAllowedInbounds(resellerID int) ([]AllowedInboundView, error) {
	r, err := s.GetReseller(resellerID)
	if err != nil {
		return nil, err
	}
	ids := parseAllowedInbounds(r.AllowedInbounds)
	if len(ids) == 0 {
		return []AllowedInboundView{}, nil
	}
	var inbounds []model.Inbound
	if err := s.db().Select("id, remark, protocol, port, enable").Where("id IN ?", ids).Order("id ASC").Find(&inbounds).Error; err != nil {
		return nil, err
	}
	out := make([]AllowedInboundView, 0, len(inbounds))
	for _, inb := range inbounds {
		out = append(out, AllowedInboundView{
			Id:       inb.Id,
			Remark:   inb.Remark,
			Protocol: string(inb.Protocol),
			Port:     inb.Port,
			Enable:   inb.Enable,
		})
	}
	return out, nil
}

func (s *ResellerService) loadClientView(tx *gorm.DB, rc model.ResellerClient) (*ResellerClientView, error) {
	var cr model.ClientRecord
	if err := tx.First(&cr, rc.ClientId).Error; err != nil {
		return nil, ErrResellerClientFound
	}
	var memberships []model.ClientInbound
	_ = tx.Where("client_id = ?", cr.Id).Order("inbound_id ASC").Find(&memberships).Error
	inbIDs := make([]int, 0, len(memberships))
	for _, m := range memberships {
		inbIDs = append(inbIDs, m.InboundId)
	}
	used := s.readClientUsedBytes(tx, cr.Email)
	return &ResellerClientView{
		ClientId:      cr.Id,
		Email:         cr.Email,
		SubID:         cr.SubID,
		UUID:          cr.UUID,
		Enable:        cr.Enable,
		TotalGB:       cr.TotalGB,
		ExpiryTime:    cr.ExpiryTime,
		InboundIds:    inbIDs,
		UsedBytes:     used,
		SyncState:     rc.SyncState,
		LastSyncError: rc.LastSyncError,
		LastSyncAt:    rc.LastSyncAt,
		LastOpId:      rc.LastOpId,
		CreatedAt:     rc.CreatedAt,
	}, nil
}

func (s *ResellerService) ListClients(resellerID int) ([]ResellerClientView, error) {
	var links []model.ResellerClient
	if err := s.db().Where("reseller_id = ?", resellerID).Order("id DESC").Find(&links).Error; err != nil {
		return nil, err
	}
	out := make([]ResellerClientView, 0, len(links))
	for _, rc := range links {
		view, err := s.loadClientView(s.db(), rc)
		if err != nil {
			continue
		}
		out = append(out, *view)
	}
	return out, nil
}

func (s *ResellerService) GetClient(resellerID, clientID int) (*ResellerClientView, error) {
	var rc model.ResellerClient
	if err := s.db().Where("reseller_id = ? AND client_id = ?", resellerID, clientID).First(&rc).Error; err != nil {
		return nil, ErrResellerClientFound
	}
	return s.loadClientView(s.db(), rc)
}
