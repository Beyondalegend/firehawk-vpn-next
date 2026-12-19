package model

// Reseller represents a reseller account with independent credentials, limits, pricing, and credit balance.
type Reseller struct {
	Id                   int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Username             string `json:"username" gorm:"uniqueIndex;not null"`
	PasswordHash         string `json:"-" gorm:"column:password_hash;not null"`
	DisplayName          string `json:"displayName" gorm:"column:display_name;not null;default:''"`
	Active               bool   `json:"active" gorm:"not null;default:true"`
	SuspendedReason      string `json:"suspendedReason" gorm:"column:suspended_reason;not null;default:''"`
	LoginEpoch           int64  `json:"-" gorm:"column:login_epoch;not null;default:0"`
	LastLoginAt          int64  `json:"lastLoginAt" gorm:"column:last_login_at;not null;default:0"`
	LastLoginIP          string `json:"lastLoginIp" gorm:"column:last_login_ip;not null;default:''"`
	TotpSecret           string `json:"-" gorm:"column:totp_secret;not null;default:''"`
	TotpEnabled          bool   `json:"totpEnabled" gorm:"column:totp_enabled;not null;default:false"`
	TotalQuotaBytes      int64  `json:"totalQuotaBytes" gorm:"column:total_quota_bytes;not null;default:0"`
	ArchivedUsedBytes    int64  `json:"archivedUsedBytes" gorm:"column:archived_used_bytes;not null;default:0"`
	MaxClients           int    `json:"maxClients" gorm:"column:max_clients;not null;default:0"`
	ExpiryTime           int64  `json:"expiryTime" gorm:"column:expiry_time;not null;default:0"`
	AllowedInbounds      string `json:"allowedInbounds" gorm:"column:allowed_inbounds;not null;default:'[]'"`
	AutoSuspend          bool   `json:"autoSuspend" gorm:"column:auto_suspend;not null;default:true"`
	QuotaMode            string `json:"quotaMode" gorm:"column:quota_mode;not null;default:'usage'"`
	BalanceCents         int64  `json:"balanceCents" gorm:"column:balance_cents;not null;default:0"`
	AllowNegativeBalance bool   `json:"allowNegativeBalance" gorm:"column:allow_negative_balance;not null;default:false"`
	CreditLimitCents     int64  `json:"creditLimitCents" gorm:"column:credit_limit_cents;not null;default:0"`
	Currency             string `json:"currency" gorm:"not null;default:'USD'"`
	PricePerGBCents      int64  `json:"pricePerGbCents" gorm:"column:price_per_gb_cents;not null;default:0"`
	PricePerMonthCents   int64  `json:"pricePerMonthCents" gorm:"column:price_per_month_cents;not null;default:0"`
	BaseClientFeeCents   int64  `json:"baseClientFeeCents" gorm:"column:base_client_fee_cents;not null;default:0"`
	BrandingJSON         string `json:"brandingJson" gorm:"column:branding_json;not null;default:'{}'"`
	Telegram             string `json:"telegram" gorm:"not null;default:''"`
	Note                 string `json:"note" gorm:"not null;default:''"`
	CreatedAt            int64  `json:"createdAt" gorm:"column:created_at;not null;default:0"`
	UpdatedAt            int64  `json:"updatedAt" gorm:"column:updated_at;not null;default:0"`
}

func (Reseller) TableName() string { return "resellers" }

// ResellerClient links a normalized ClientRecord to its owning Reseller.
type ResellerClient struct {
	Id         int   `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerId int   `json:"resellerId" gorm:"column:reseller_id;index;not null"`
	ClientId   int   `json:"clientId" gorm:"column:client_id;uniqueIndex;not null"`
	CreatedAt  int64 `json:"createdAt" gorm:"column:created_at;not null;default:0"`
}

func (ResellerClient) TableName() string { return "reseller_clients" }

// ResellerLedger is an append-only financial transaction record using integer minor units.
type ResellerLedger struct {
	Id                int     `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerId        int     `json:"resellerId" gorm:"column:reseller_id;index;not null"`
	DeltaCents        int64   `json:"deltaCents" gorm:"column:delta_cents;not null"`
	BalanceAfterCents int64   `json:"balanceAfterCents" gorm:"column:balance_after_cents;not null"`
	Currency          string  `json:"currency" gorm:"not null;default:'USD'"`
	Kind              string  `json:"kind" gorm:"index;not null"`
	RefType           string  `json:"refType" gorm:"column:ref_type;not null;default:''"`
	RefId             string  `json:"refId" gorm:"column:ref_id;index;not null;default:''"`
	IdempotencyKey    *string `json:"idempotencyKey,omitempty" gorm:"column:idempotency_key;uniqueIndex"`
	ActorType         string  `json:"actorType" gorm:"column:actor_type;not null"`
	ActorId           int     `json:"actorId" gorm:"column:actor_id;not null;default:0"`
	Description       string  `json:"description" gorm:"not null;default:''"`
	CreatedAt         int64   `json:"createdAt" gorm:"column:created_at;index;not null;default:0"`
}

func (ResellerLedger) TableName() string { return "reseller_ledger" }

// ResellerAuditLog is an append-only security and operations audit record.
type ResellerAuditLog struct {
	Id         int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ActorType  string `json:"actorType" gorm:"column:actor_type;index;not null"`
	ActorId    int    `json:"actorId" gorm:"column:actor_id;not null;default:0"`
	ResellerId *int   `json:"resellerId,omitempty" gorm:"column:reseller_id;index"`
	Action     string `json:"action" gorm:"index;not null"`
	TargetType string `json:"targetType" gorm:"column:target_type;not null;default:''"`
	TargetId   string `json:"targetId" gorm:"column:target_id;not null;default:''"`
	IP         string `json:"ip" gorm:"not null;default:''"`
	UserAgent  string `json:"userAgent" gorm:"column:user_agent;not null;default:''"`
	DetailJSON string `json:"detailJson" gorm:"column:detail_json;not null;default:'{}'"`
	CreatedAt  int64  `json:"createdAt" gorm:"column:created_at;index;not null;default:0"`
}

func (ResellerAuditLog) TableName() string { return "reseller_audit_logs" }
