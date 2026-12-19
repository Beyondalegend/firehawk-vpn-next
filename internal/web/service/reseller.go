package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/util/crypto"
	"github.com/mhsanaei/3x-ui/v3/internal/util/random"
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
	TotalClients      int64 `json:"totalClients"`
	ActiveClients     int64 `json:"activeClients"`
	ExpiredClients    int64 `json:"expiredClients"`
	TrafficUsedBytes  int64 `json:"trafficUsedBytes"`
	ArchivedUsedBytes int64 `json:"archivedUsedBytes"`
	TotalQuotaBytes   int64 `json:"totalQuotaBytes"`
	BalanceCents      int64 `json:"balanceCents"`
	CreditLimitCents  int64 `json:"creditLimitCents"`
	Currency          string `json:"currency"`
	MaxClients        int   `json:"maxClients"`
	ExpiryTime        int64 `json:"expiryTime"`
}

type ResellerSummary struct {
	model.Reseller
	ClientCount      int64 `json:"clientCount"`
	TrafficUsedBytes int64 `json:"trafficUsedBytes"`
}

type ResellerClientView struct {
	ClientId   int    `json:"clientId"`
	Email      string `json:"email"`
	SubID      string `json:"subId"`
	UUID       string `json:"uuid"`
	Enable     bool   `json:"enable"`
	TotalGB    int64  `json:"totalGB"`
	ExpiryTime int64  `json:"expiryTime"`
	InboundIds []int  `json:"inboundIds"`
	UsedBytes  int64  `json:"usedBytes"`
	CreatedAt  int64  `json:"createdAt"`
}

type ResellerCreateClientInput struct {
	Email      string
	InboundIDs []int
	QuotaGB    int64
	Months     int
	ExpiryTime int64
	Enable     *bool
	Comment    string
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
	dbOverride *gorm.DB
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

// CalculateClientCostCents computes pricing strictly server-side in integer minor units.
func CalculateClientCostCents(r *model.Reseller, quotaGB int64, months int) int64 {
	if r == nil {
		return 0
	}
	if quotaGB < 0 {
		quotaGB = 0
	}
	if months < 0 {
		months = 0
	}
	var total int64
	if r.BaseClientFeeCents > 0 {
		total += r.BaseClientFeeCents
	}
	if r.PricePerGBCents > 0 && quotaGB > 0 {
		total += quotaGB * r.PricePerGBCents
	}
	if r.PricePerMonthCents > 0 && months > 0 {
		total += int64(months) * r.PricePerMonthCents
	}
	if total < 0 {
		return 0
	}
	return total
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
	var sum int64
	err := tx.Raw(`
		SELECT COALESCE(SUM(COALESCE(gt.up, 0) + COALESCE(gt.down, 0)), 0)
		FROM reseller_clients rc
		LEFT JOIN clients cr ON cr.id = rc.client_id
		LEFT JOIN client_global_traffics gt ON gt.email = cr.email
		WHERE rc.reseller_id = ?`, resellerID).Scan(&sum).Error
	if err != nil {
		// Graceful fallback if client_global_traffics is empty or not migrated in minimal unit DBs.
		return 0, nil
	}
	return sum, nil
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
	var used int64
	_ = tx.Raw(`SELECT COALESCE(up, 0) + COALESCE(down, 0) FROM client_global_traffics WHERE email = ?`, cr.Email).Scan(&used).Error
	return &ResellerClientView{
		ClientId:   cr.Id,
		Email:      cr.Email,
		SubID:      cr.SubID,
		UUID:       cr.UUID,
		Enable:     cr.Enable,
		TotalGB:    cr.TotalGB,
		ExpiryTime: cr.ExpiryTime,
		InboundIds: inbIDs,
		UsedBytes:  used,
		CreatedAt:  rc.CreatedAt,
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

func (s *ResellerService) CreateClient(resellerID int, in ResellerCreateClientInput, meta AuditMeta) (*ResellerClientView, error) {
	email := strings.TrimSpace(in.Email)
	if email == "" || validateClientEmail(email) != nil {
		return nil, ErrInvalidInput
	}
	if in.QuotaGB < 0 || in.Months < 0 {
		return nil, ErrInvalidInput
	}
	var view *ResellerClientView
	err := s.db().Transaction(func(tx *gorm.DB) error {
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
		for _, inbID := range in.InboundIDs {
			if !slices.Contains(allowed, inbID) {
				return ErrInboundNotAllowed
			}
		}
		quotaBytes := in.QuotaGB * gbBytes
		if r.TotalQuotaBytes > 0 {
			used, _ := s.computeResellerTrafficUsed(tx, resellerID)
			if r.QuotaMode == ResellerQuotaModeAllocation {
				var allocated int64
				_ = tx.Raw(`SELECT COALESCE(SUM(cr.total_gb), 0) FROM reseller_clients rc JOIN clients cr ON cr.id = rc.client_id WHERE rc.reseller_id = ?`, resellerID).Scan(&allocated)
				if allocated+quotaBytes > r.TotalQuotaBytes {
					return ErrQuotaExceeded
				}
			} else if used+r.ArchivedUsedBytes >= r.TotalQuotaBytes {
				return ErrQuotaExceeded
			}
		}
		var dup int64
		if err := tx.Model(&model.ClientRecord{}).Where("email = ?", email).Count(&dup).Error; err != nil {
			return err
		}
		if dup > 0 {
			return ErrClientEmailExists
		}
		enable := true
		if in.Enable != nil {
			enable = *in.Enable
		}
		expiry := in.ExpiryTime
		if expiry == 0 && in.Months > 0 {
			expiry = time.Now().Add(time.Duration(in.Months) * 30 * 24 * time.Hour).UnixMilli()
		}
		now := time.Now().UnixMilli()
		cr := model.ClientRecord{
			Email:      email,
			SubID:      random.Seq(16),
			UUID:       uuid.NewString(),
			Enable:     enable,
			TotalGB:    quotaBytes,
			ExpiryTime: expiry,
			Comment:    strings.TrimSpace(in.Comment),
			CreatedAt:  now,
			UpdatedAt:  now,
		}
		if err := tx.Create(&cr).Error; err != nil {
			return err
		}
		for _, inbID := range in.InboundIDs {
			ci := model.ClientInbound{ClientId: cr.Id, InboundId: inbID}
			if err := tx.Create(&ci).Error; err != nil {
				return err
			}
		}
		rc := model.ResellerClient{ResellerId: resellerID, ClientId: cr.Id, CreatedAt: now}
		if err := tx.Create(&rc).Error; err != nil {
			return err
		}
		cost := CalculateClientCostCents(&r, in.QuotaGB, in.Months)
		if cost > 0 {
			_, err := s.adjustBalanceTx(tx, resellerID, BalanceAdjustmentInput{
				DeltaCents:  -cost,
				Kind:        LedgerKindClientCreate,
				RefType:     "client",
				RefID:       fmt.Sprint(cr.Id),
				Description: fmt.Sprintf("Create client %s (%dGB, %dmo)", cr.Email, in.QuotaGB, in.Months),
			}, meta)
			if err != nil {
				return err
			}
		}
		rid := resellerID
		if err := recordAuditTx(tx, meta, &rid, "client.create", "client", fmt.Sprint(cr.Id), map[string]any{
			"email":     cr.Email,
			"quotaGB":   in.QuotaGB,
			"months":    in.Months,
			"costCents": cost,
		}); err != nil {
			return err
		}
		var err error
		view, err = s.loadClientView(tx, rc)
		return err
	})
	return view, err
}

func (s *ResellerService) UpdateClient(resellerID, clientID int, in ResellerUpdateClientInput, meta AuditMeta) (*ResellerClientView, error) {
	var view *ResellerClientView
	err := s.db().Transaction(func(tx *gorm.DB) error {
		var rc model.ResellerClient
		if err := tx.Where("reseller_id = ? AND client_id = ?", resellerID, clientID).First(&rc).Error; err != nil {
			return ErrResellerClientFound
		}
		var cr model.ClientRecord
		if err := tx.First(&cr, clientID).Error; err != nil {
			return ErrResellerClientFound
		}
		var r model.Reseller
		if err := tx.First(&r, resellerID).Error; err != nil {
			return ErrResellerNotFound
		}
		updates := map[string]any{"updated_at": time.Now().UnixMilli()}
		if in.QuotaGB != nil {
			if *in.QuotaGB < 0 {
				return ErrInvalidInput
			}
			newBytes := *in.QuotaGB * gbBytes
			if r.TotalQuotaBytes > 0 && r.QuotaMode == ResellerQuotaModeAllocation && newBytes > cr.TotalGB {
				var allocated int64
				_ = tx.Raw(`SELECT COALESCE(SUM(cr2.total_gb), 0) FROM reseller_clients rc2 JOIN clients cr2 ON cr2.id = rc2.client_id WHERE rc2.reseller_id = ?`, resellerID).Scan(&allocated)
				if allocated+(newBytes-cr.TotalGB) > r.TotalQuotaBytes {
					return ErrQuotaExceeded
				}
			}
			updates["total_gb"] = newBytes
		}
		if in.ExpiryTime != nil {
			updates["expiry_time"] = *in.ExpiryTime
		}
		if in.Enable != nil {
			updates["enable"] = *in.Enable
		}
		if in.Comment != nil {
			updates["comment"] = strings.TrimSpace(*in.Comment)
		}
		if err := tx.Model(&model.ClientRecord{}).Where("id = ?", clientID).Updates(updates).Error; err != nil {
			return err
		}
		rid := resellerID
		if err := recordAuditTx(tx, meta, &rid, "client.update", "client", fmt.Sprint(clientID), updates); err != nil {
			return err
		}
		var err error
		view, err = s.loadClientView(tx, rc)
		return err
	})
	return view, err
}

func (s *ResellerService) RenewClient(resellerID, clientID int, addMonths int, addQuotaGB int64, meta AuditMeta) (*ResellerClientView, error) {
	if addMonths < 0 || addQuotaGB < 0 || (addMonths == 0 && addQuotaGB == 0) {
		return nil, ErrInvalidInput
	}
	var view *ResellerClientView
	err := s.db().Transaction(func(tx *gorm.DB) error {
		var rc model.ResellerClient
		if err := tx.Where("reseller_id = ? AND client_id = ?", resellerID, clientID).First(&rc).Error; err != nil {
			return ErrResellerClientFound
		}
		var cr model.ClientRecord
		if err := tx.First(&cr, clientID).Error; err != nil {
			return ErrResellerClientFound
		}
		var r model.Reseller
		if err := tx.First(&r, resellerID).Error; err != nil {
			return ErrResellerNotFound
		}
		baseExpiry := cr.ExpiryTime
		now := time.Now().UnixMilli()
		if baseExpiry < now {
			baseExpiry = now
		}
		newExpiry := cr.ExpiryTime
		if addMonths > 0 {
			newExpiry = baseExpiry + int64(addMonths)*30*24*int64(time.Hour/time.Millisecond)
		}
		newQuota := cr.TotalGB + addQuotaGB*gbBytes
		cost := int64(math.Max(0, float64(addQuotaGB*r.PricePerGBCents+int64(addMonths)*r.PricePerMonthCents)))
		if cost > 0 {
			_, err := s.adjustBalanceTx(tx, resellerID, BalanceAdjustmentInput{
				DeltaCents:  -cost,
				Kind:        LedgerKindClientRenew,
				RefType:     "client",
				RefID:       fmt.Sprint(clientID),
				Description: fmt.Sprintf("Renew client %s (+%dGB, +%dmo)", cr.Email, addQuotaGB, addMonths),
			}, meta)
			if err != nil {
				return err
			}
		}
		if err := tx.Model(&model.ClientRecord{}).Where("id = ?", clientID).Updates(map[string]any{
			"expiry_time": newExpiry,
			"total_gb":    newQuota,
			"enable":      true,
			"updated_at":  now,
		}).Error; err != nil {
			return err
		}
		rid := resellerID
		if err := recordAuditTx(tx, meta, &rid, "client.renew", "client", fmt.Sprint(clientID), map[string]any{
			"addMonths":  addMonths,
			"addQuotaGB": addQuotaGB,
			"costCents":  cost,
		}); err != nil {
			return err
		}
		var err error
		view, err = s.loadClientView(tx, rc)
		return err
	})
	return view, err
}

func (s *ResellerService) DeleteClient(resellerID, clientID int, meta AuditMeta) error {
	return s.db().Transaction(func(tx *gorm.DB) error {
		var rc model.ResellerClient
		if err := tx.Where("reseller_id = ? AND client_id = ?", resellerID, clientID).First(&rc).Error; err != nil {
			return ErrResellerClientFound
		}
		var cr model.ClientRecord
		if err := tx.First(&cr, clientID).Error; err != nil {
			return ErrResellerClientFound
		}
		var used int64
		_ = tx.Raw(`SELECT COALESCE(up, 0) + COALESCE(down, 0) FROM client_global_traffics WHERE email = ?`, cr.Email).Scan(&used).Error
		if used > 0 {
			if err := tx.Model(&model.Reseller{}).Where("id = ?", resellerID).Updates(map[string]any{
				"archived_used_bytes": gorm.Expr("archived_used_bytes + ?", used),
				"updated_at":          time.Now().UnixMilli(),
			}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("client_id = ?", clientID).Delete(&model.ClientInbound{}).Error; err != nil {
			return err
		}
		if err := tx.Where("reseller_id = ? AND client_id = ?", resellerID, clientID).Delete(&model.ResellerClient{}).Error; err != nil {
			return err
		}
		if err := tx.Delete(&model.ClientRecord{}, clientID).Error; err != nil {
			return err
		}
		rid := resellerID
		return recordAuditTx(tx, meta, &rid, "client.delete", "client", fmt.Sprint(clientID), map[string]any{
			"email":         cr.Email,
			"archivedBytes": used,
		})
	})
}
