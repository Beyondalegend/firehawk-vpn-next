package controller

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/web/middleware"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"github.com/mhsanaei/3x-ui/v3/internal/web/session"
)

const ctxResellerKey = "firehawk_reseller"

func resellerAuditMeta(c *gin.Context, actorType string, actorID int) service.AuditMeta {
	return service.AuditMeta{
		ActorType: actorType,
		ActorID:   actorID,
		IP:        getRemoteIp(c),
		UserAgent: c.Request.UserAgent(),
	}
}

func mapResellerError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidInput):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": err.Error()})
	case errors.Is(err, service.ErrInvalidCredentials):
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "msg": "invalid credentials"})
	case errors.Is(err, service.ErrResellerSuspended), errors.Is(err, service.ErrResellerExpired):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "msg": err.Error()})
	case errors.Is(err, service.ErrResellerNotFound), errors.Is(err, service.ErrResellerClientFound), errors.Is(err, service.ErrResellerOperationNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "msg": err.Error()})
	case errors.Is(err, service.ErrResellerConflict), errors.Is(err, service.ErrClientEmailExists), errors.Is(err, service.ErrResellerIdempotencyClash):
		c.JSON(http.StatusConflict, gin.H{"success": false, "msg": err.Error()})
	case errors.Is(err, service.ErrInsufficientBalance),
		errors.Is(err, service.ErrClientLimitReached),
		errors.Is(err, service.ErrQuotaExceeded),
		errors.Is(err, service.ErrInboundNotAllowed):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "msg": err.Error()})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "msg": "internal error"})
	}
}

func parsePositiveID(c *gin.Context, param string) (int, bool) {
	id, err := strconv.Atoi(c.Param(param))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid id"})
		return 0, false
	}
	return id, true
}

func parsePagination(c *gin.Context) (limit, offset int) {
	limit, _ = strconv.Atoi(c.DefaultQuery("limit", "50"))
	offset, _ = strconv.Atoi(c.DefaultQuery("offset", "0"))
	return limit, offset
}

// ResellerAdminController serves Super Admin reseller management under /panel/api/admin/resellers.
type ResellerAdminController struct {
	svc *service.ResellerService
}

func NewResellerAdminController(g *gin.RouterGroup, svc *service.ResellerService) *ResellerAdminController {
	if svc == nil {
		svc = service.NewResellerService()
	}
	a := &ResellerAdminController{svc: svc}
	a.initRouter(g)
	return a
}

func (a *ResellerAdminController) initRouter(g *gin.RouterGroup) {
	g.GET("", a.list)
	g.POST("", a.create)
	g.GET("/:id", a.get)
	g.PATCH("/:id", a.update)
	g.POST("/:id/suspend", a.suspend)
	g.POST("/:id/restore", a.restore)
	g.POST("/:id/reset-password", a.resetPassword)
	g.POST("/:id/balance", a.adjustBalance)
	g.GET("/:id/ledger", a.ledger)
	g.GET("/:id/audit", a.audit)
	g.GET("/:id/operations", a.operations)
	g.POST("/:id/operations/:opId/reconcile", a.reconcileOperation)
}

func (a *ResellerAdminController) adminMeta(c *gin.Context) service.AuditMeta {
	actorID := 0
	if u := session.GetLoginUser(c); u != nil {
		actorID = u.Id
	}
	return resellerAuditMeta(c, service.ActorAdmin, actorID)
}

func (a *ResellerAdminController) list(c *gin.Context) {
	rows, err := a.svc.ListResellers()
	if err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": rows})
}

func (a *ResellerAdminController) get(c *gin.Context) {
	id, ok := parsePositiveID(c, "id")
	if !ok {
		return
	}
	r, err := a.svc.GetReseller(id)
	if err != nil {
		mapResellerError(c, err)
		return
	}
	stats, _ := a.svc.GetStats(id)
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": gin.H{"reseller": r, "stats": stats}})
}

type adminCreateResellerReq struct {
	Username             string `json:"username"`
	Password             string `json:"password"`
	DisplayName          string `json:"displayName"`
	TotalQuotaBytes      int64  `json:"totalQuotaBytes"`
	MaxClients           int    `json:"maxClients"`
	ExpiryTime           int64  `json:"expiryTime"`
	AllowedInbounds      []int  `json:"allowedInbounds"`
	AutoSuspend          *bool  `json:"autoSuspend"`
	QuotaMode            string `json:"quotaMode"`
	AllowNegativeBalance bool   `json:"allowNegativeBalance"`
	CreditLimitCents     int64  `json:"creditLimitCents"`
	Currency             string `json:"currency"`
	PricePerGBCents      int64  `json:"pricePerGbCents"`
	PricePerMonthCents   int64  `json:"pricePerMonthCents"`
	BaseClientFeeCents   int64  `json:"baseClientFeeCents"`
	Telegram             string `json:"telegram"`
	Note                 string `json:"note"`
}

func (a *ResellerAdminController) create(c *gin.Context) {
	var req adminCreateResellerReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid payload"})
		return
	}
	r, err := a.svc.CreateReseller(service.ResellerCreateInput{
		Username:             req.Username,
		Password:             req.Password,
		DisplayName:          req.DisplayName,
		TotalQuotaBytes:      req.TotalQuotaBytes,
		MaxClients:           req.MaxClients,
		ExpiryTime:           req.ExpiryTime,
		AllowedInbounds:      req.AllowedInbounds,
		AutoSuspend:          req.AutoSuspend,
		QuotaMode:            req.QuotaMode,
		AllowNegativeBalance: req.AllowNegativeBalance,
		CreditLimitCents:     req.CreditLimitCents,
		Currency:             req.Currency,
		PricePerGBCents:      req.PricePerGBCents,
		PricePerMonthCents:   req.PricePerMonthCents,
		BaseClientFeeCents:   req.BaseClientFeeCents,
		Telegram:             req.Telegram,
		Note:                 req.Note,
	}, a.adminMeta(c))
	if err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "obj": r})
}

type adminUpdateResellerReq struct {
	DisplayName          *string `json:"displayName"`
	TotalQuotaBytes      *int64  `json:"totalQuotaBytes"`
	MaxClients           *int    `json:"maxClients"`
	ExpiryTime           *int64  `json:"expiryTime"`
	AllowedInbounds      *[]int  `json:"allowedInbounds"`
	AutoSuspend          *bool   `json:"autoSuspend"`
	QuotaMode            *string `json:"quotaMode"`
	AllowNegativeBalance *bool   `json:"allowNegativeBalance"`
	CreditLimitCents     *int64  `json:"creditLimitCents"`
	Currency             *string `json:"currency"`
	PricePerGBCents      *int64  `json:"pricePerGbCents"`
	PricePerMonthCents   *int64  `json:"pricePerMonthCents"`
	BaseClientFeeCents   *int64  `json:"baseClientFeeCents"`
	Telegram             *string `json:"telegram"`
	Note                 *string `json:"note"`
}

func (a *ResellerAdminController) update(c *gin.Context) {
	id, ok := parsePositiveID(c, "id")
	if !ok {
		return
	}
	var req adminUpdateResellerReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid payload"})
		return
	}
	r, err := a.svc.UpdateReseller(id, service.ResellerUpdateInput{
		DisplayName:          req.DisplayName,
		TotalQuotaBytes:      req.TotalQuotaBytes,
		MaxClients:           req.MaxClients,
		ExpiryTime:           req.ExpiryTime,
		AllowedInbounds:      req.AllowedInbounds,
		AutoSuspend:          req.AutoSuspend,
		QuotaMode:            req.QuotaMode,
		AllowNegativeBalance: req.AllowNegativeBalance,
		CreditLimitCents:     req.CreditLimitCents,
		Currency:             req.Currency,
		PricePerGBCents:      req.PricePerGBCents,
		PricePerMonthCents:   req.PricePerMonthCents,
		BaseClientFeeCents:   req.BaseClientFeeCents,
		Telegram:             req.Telegram,
		Note:                 req.Note,
	}, a.adminMeta(c))
	if err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": r})
}

func (a *ResellerAdminController) suspend(c *gin.Context) {
	id, ok := parsePositiveID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	_ = c.ShouldBindJSON(&req)
	if err := a.svc.SuspendReseller(id, req.Reason, a.adminMeta(c)); err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (a *ResellerAdminController) restore(c *gin.Context) {
	id, ok := parsePositiveID(c, "id")
	if !ok {
		return
	}
	if err := a.svc.RestoreReseller(id, a.adminMeta(c)); err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (a *ResellerAdminController) resetPassword(c *gin.Context) {
	id, ok := parsePositiveID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid payload"})
		return
	}
	if err := a.svc.ResetPassword(id, req.Password, a.adminMeta(c)); err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (a *ResellerAdminController) adjustBalance(c *gin.Context) {
	id, ok := parsePositiveID(c, "id")
	if !ok {
		return
	}
	var req struct {
		DeltaCents     int64  `json:"deltaCents"`
		Kind           string `json:"kind"`
		IdempotencyKey string `json:"idempotencyKey"`
		Description    string `json:"description"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid payload"})
		return
	}
	entry, err := a.svc.AdjustBalance(id, service.BalanceAdjustmentInput{
		DeltaCents:     req.DeltaCents,
		Kind:           req.Kind,
		RefType:        "admin_manual",
		IdempotencyKey: req.IdempotencyKey,
		Description:    req.Description,
	}, a.adminMeta(c))
	if err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": entry})
}

func (a *ResellerAdminController) ledger(c *gin.Context) {
	id, ok := parsePositiveID(c, "id")
	if !ok {
		return
	}
	limit, offset := parsePagination(c)
	rows, err := a.svc.ListLedger(id, limit, offset)
	if err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": rows})
}

func (a *ResellerAdminController) audit(c *gin.Context) {
	id, ok := parsePositiveID(c, "id")
	if !ok {
		return
	}
	limit, offset := parsePagination(c)
	rows, err := a.svc.ListAuditLogs(id, limit, offset)
	if err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": rows})
}

func (a *ResellerAdminController) operations(c *gin.Context) {
	id, ok := parsePositiveID(c, "id")
	if !ok {
		return
	}
	limit, offset := parsePagination(c)
	rows, err := a.svc.ListOperations(id, limit, offset)
	if err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": rows})
}

func (a *ResellerAdminController) reconcileOperation(c *gin.Context) {
	id, ok := parsePositiveID(c, "id")
	if !ok {
		return
	}
	opID, ok := parsePositiveID(c, "opId")
	if !ok {
		return
	}
	op, err := a.svc.ReconcileOperation(id, opID, a.adminMeta(c))
	if err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": op})
}

// ResellerPortalController serves the isolated reseller API under /reseller/api.
type ResellerPortalController struct {
	svc     *service.ResellerService
	limiter *loginLimiter
}

func NewResellerPortalController(g *gin.RouterGroup, svc *service.ResellerService) *ResellerPortalController {
	if svc == nil {
		svc = service.NewResellerService()
	}
	a := &ResellerPortalController{
		svc:     svc,
		limiter: newLoginLimiter(loginLimitMaxFailures, loginLimitWindow, loginLimitCooldown),
	}
	a.initRouter(g)
	return a
}

func (a *ResellerPortalController) initRouter(g *gin.RouterGroup) {
	// Isolated Reseller Portal SPA shell (CSRF token + favicons injected by serveDistPage).
	g.GET("/reseller", func(c *gin.Context) { serveDistPage(c, "reseller.html") })
	g.GET("/reseller/", func(c *gin.Context) { serveDistPage(c, "reseller.html") })

	r := g.Group("/reseller/api")
	r.Use(middleware.CSRFMiddleware(getRemoteIp))
	r.POST("/login", middleware.MaxBodyBytes(16<<10), a.login)

	authed := r.Group("")
	authed.Use(a.requireReseller)
	authed.POST("/logout", a.logout)
	authed.GET("/me", a.me)
	authed.GET("/stats", a.stats)
	authed.GET("/inbounds", a.inbounds)
	authed.GET("/clients", a.listClients)
	authed.POST("/clients", a.createClient)
	authed.GET("/clients/:clientId", a.getClient)
	authed.PATCH("/clients/:clientId", a.updateClient)
	authed.POST("/clients/:clientId/renew", a.renewClient)
	authed.POST("/clients/:clientId/suspend", a.suspendClient)
	authed.POST("/clients/:clientId/restore", a.restoreClient)
	authed.DELETE("/clients/:clientId", a.deleteClient)
	authed.GET("/ledger", a.ledger)
	authed.GET("/audit", a.audit)
	authed.GET("/operations", a.operations)
	authed.POST("/operations/:opId/reconcile", a.reconcileOperation)
}

func (a *ResellerPortalController) requireReseller(c *gin.Context) {
	r := session.GetLoginReseller(c)
	if r == nil {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "msg": "authentication required"})
		return
	}
	c.Set(ctxResellerKey, r.Id)
	c.Next()
}

func currentResellerID(c *gin.Context) int {
	return c.GetInt(ctxResellerKey)
}

func (a *ResellerPortalController) login(c *gin.Context) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid payload"})
		return
	}
	if len(req.Username) > 64 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid payload"})
		return
	}
	ip := getRemoteIp(c)
	if _, ok := a.limiter.allow(ip, req.Username); !ok {
		c.JSON(http.StatusTooManyRequests, gin.H{"success": false, "msg": "too many login attempts"})
		return
	}
	r, err := a.svc.Authenticate(req.Username, req.Password, ip, c.Request.UserAgent())
	if err != nil {
		a.limiter.registerFailure(ip, req.Username)
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "msg": "invalid credentials"})
		return
	}
	a.limiter.registerSuccess(ip, req.Username)
	if err := session.SetLoginReseller(c, r); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "msg": "session error"})
		return
	}
	csrfToken, err := session.EnsureCSRFToken(c)
	if err == nil && csrfToken != "" {
		c.Header("X-CSRF-Token", csrfToken)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": r, "csrfToken": csrfToken})
}

func (a *ResellerPortalController) logout(c *gin.Context) {
	if rid := currentResellerID(c); rid > 0 {
		_ = session.BumpResellerLoginEpoch(rid)
	}
	_ = session.ClearResellerSession(c)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (a *ResellerPortalController) me(c *gin.Context) {
	r, err := a.svc.GetReseller(currentResellerID(c))
	if err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": r})
}

func (a *ResellerPortalController) stats(c *gin.Context) {
	st, err := a.svc.GetStats(currentResellerID(c))
	if err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": st})
}

func (a *ResellerPortalController) inbounds(c *gin.Context) {
	rows, err := a.svc.ListAllowedInbounds(currentResellerID(c))
	if err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": rows})
}

func (a *ResellerPortalController) listClients(c *gin.Context) {
	rows, err := a.svc.ListClients(currentResellerID(c))
	if err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": rows})
}

func (a *ResellerPortalController) getClient(c *gin.Context) {
	clientID, ok := parsePositiveID(c, "clientId")
	if !ok {
		return
	}
	row, err := a.svc.GetClient(currentResellerID(c), clientID)
	if err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": row})
}

// Strict DTO: ignores any caller-supplied resellerId, price, balanceCents, UUID, or role.
type resellerCreateClientReq struct {
	Email          string `json:"email"`
	InboundIDs     []int  `json:"inboundIds"`
	QuotaGB        int64  `json:"quotaGB"`
	Months         int    `json:"months"`
	ExpiryTime     int64  `json:"expiryTime"`
	Enable         *bool  `json:"enable"`
	Comment        string `json:"comment"`
	IdempotencyKey string `json:"idempotencyKey"`
}

func (a *ResellerPortalController) createClient(c *gin.Context) {
	var req resellerCreateClientReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid payload"})
		return
	}
	idem := req.IdempotencyKey
	if idem == "" {
		idem = c.GetHeader("Idempotency-Key")
	}
	rid := currentResellerID(c)
	res, err := a.svc.CreateClient(c.Request.Context(), rid, service.ResellerCreateClientInput{
		Email:          req.Email,
		InboundIDs:     req.InboundIDs,
		QuotaGB:        req.QuotaGB,
		Months:         req.Months,
		ExpiryTime:     req.ExpiryTime,
		Enable:         req.Enable,
		Comment:        req.Comment,
		IdempotencyKey: idem,
	}, resellerAuditMeta(c, service.ActorReseller, rid))
	if err != nil {
		if res != nil {
			c.JSON(http.StatusBadGateway, gin.H{"success": false, "msg": "runtime synchronization failed; check operation status", "obj": res})
			return
		}
		mapResellerError(c, err)
		return
	}
	status := http.StatusCreated
	if res.RuntimeSync == service.RuntimeSyncQueued {
		status = http.StatusAccepted
	}
	c.JSON(status, gin.H{"success": true, "obj": res})
}

func (a *ResellerPortalController) updateClient(c *gin.Context) {
	clientID, ok := parsePositiveID(c, "clientId")
	if !ok {
		return
	}
	var req struct {
		QuotaGB    *int64  `json:"quotaGB"`
		ExpiryTime *int64  `json:"expiryTime"`
		Enable     *bool   `json:"enable"`
		Comment    *string `json:"comment"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid payload"})
		return
	}
	rid := currentResellerID(c)
	res, err := a.svc.UpdateClient(c.Request.Context(), rid, clientID, service.ResellerUpdateClientInput{
		QuotaGB:    req.QuotaGB,
		ExpiryTime: req.ExpiryTime,
		Enable:     req.Enable,
		Comment:    req.Comment,
	}, service.OpTypeClientUpdate, resellerAuditMeta(c, service.ActorReseller, rid))
	if err != nil {
		if res != nil {
			c.JSON(http.StatusBadGateway, gin.H{"success": false, "msg": "runtime synchronization failed; check operation status", "obj": res})
			return
		}
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": res})
}

func (a *ResellerPortalController) renewClient(c *gin.Context) {
	clientID, ok := parsePositiveID(c, "clientId")
	if !ok {
		return
	}
	var req struct {
		AddMonths      int    `json:"addMonths"`
		AddQuotaGB     int64  `json:"addQuotaGB"`
		IdempotencyKey string `json:"idempotencyKey"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid payload"})
		return
	}
	idem := req.IdempotencyKey
	if idem == "" {
		idem = c.GetHeader("Idempotency-Key")
	}
	rid := currentResellerID(c)
	res, err := a.svc.RenewClient(c.Request.Context(), rid, clientID, req.AddMonths, req.AddQuotaGB, idem, resellerAuditMeta(c, service.ActorReseller, rid))
	if err != nil {
		if res != nil {
			c.JSON(http.StatusBadGateway, gin.H{"success": false, "msg": "runtime synchronization failed; check operation status", "obj": res})
			return
		}
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": res})
}

func (a *ResellerPortalController) setClientEnabled(c *gin.Context, enable bool) {
	clientID, ok := parsePositiveID(c, "clientId")
	if !ok {
		return
	}
	opType := service.OpTypeClientSuspend
	if enable {
		opType = service.OpTypeClientRestore
	}
	rid := currentResellerID(c)
	res, err := a.svc.UpdateClient(c.Request.Context(), rid, clientID, service.ResellerUpdateClientInput{
		Enable: &enable,
	}, opType, resellerAuditMeta(c, service.ActorReseller, rid))
	if err != nil {
		if res != nil {
			c.JSON(http.StatusBadGateway, gin.H{"success": false, "msg": "runtime synchronization failed; check operation status", "obj": res})
			return
		}
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": res})
}

func (a *ResellerPortalController) suspendClient(c *gin.Context) { a.setClientEnabled(c, false) }
func (a *ResellerPortalController) restoreClient(c *gin.Context) { a.setClientEnabled(c, true) }

func (a *ResellerPortalController) deleteClient(c *gin.Context) {
	clientID, ok := parsePositiveID(c, "clientId")
	if !ok {
		return
	}
	rid := currentResellerID(c)
	res, err := a.svc.DeleteClient(c.Request.Context(), rid, clientID, resellerAuditMeta(c, service.ActorReseller, rid))
	if err != nil {
		if res != nil {
			c.JSON(http.StatusBadGateway, gin.H{"success": false, "msg": "runtime synchronization failed; check operation status", "obj": res})
			return
		}
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": res})
}

func (a *ResellerPortalController) operations(c *gin.Context) {
	limit, offset := parsePagination(c)
	rows, err := a.svc.ListOperations(currentResellerID(c), limit, offset)
	if err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": rows})
}

func (a *ResellerPortalController) reconcileOperation(c *gin.Context) {
	opID, ok := parsePositiveID(c, "opId")
	if !ok {
		return
	}
	rid := currentResellerID(c)
	op, err := a.svc.ReconcileOperation(rid, opID, resellerAuditMeta(c, service.ActorReseller, rid))
	if err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": op})
}

func (a *ResellerPortalController) ledger(c *gin.Context) {
	limit, offset := parsePagination(c)
	rows, err := a.svc.ListLedger(currentResellerID(c), limit, offset)
	if err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": rows})
}

func (a *ResellerPortalController) audit(c *gin.Context) {
	limit, offset := parsePagination(c)
	rows, err := a.svc.ListAuditLogs(currentResellerID(c), limit, offset)
	if err != nil {
		mapResellerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": rows})
}
