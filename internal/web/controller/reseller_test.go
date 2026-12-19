package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"github.com/mhsanaei/3x-ui/v3/internal/web/session"
)

func setupResellerControllerTest(t *testing.T) (*gin.Engine, *service.ResellerService, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dbPath := filepath.Join(t.TempDir(), "reseller-http.db")
	t.Setenv("FIREHAWK_DB_FOLDER", filepath.Dir(dbPath))

	if err := database.InitDB(dbPath); err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	db := database.GetDB()
	if err := db.Create(&model.Inbound{
		Remark:         "HTTP-VLESS",
		Protocol:       model.VLESS,
		Port:           4430,
		Tag:            "in-4430",
		Enable:         true,
		Settings:       `{"clients":[],"decryption":"none","fallbacks":[]}`,
		StreamSettings: `{"network":"tcp","security":"none"}`,
		Sniffing:       `{"enabled":true,"destOverride":["http","tls"]}`,
	}).Error; err != nil {
		t.Fatalf("seed inbound: %v", err)
	}
	// Ensure clean sqlite handle close after test.
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	_ = sqlite.Open

	svc := service.NewResellerServiceWithDB(db)
	engine := gin.New()
	store := cookie.NewStore([]byte("test-secret-32-bytes-minimum-key"))
	engine.Use(sessions.Sessions("firehawk-test", store))

	g := engine.Group("/")
	g.GET("/test-csrf", func(c *gin.Context) {
		tok, err := session.EnsureCSRFToken(c)
		if err != nil {
			c.AbortWithStatus(http.StatusInternalServerError)
			return
		}
		c.JSON(http.StatusOK, gin.H{"token": tok})
	})
	api := g.Group("/panel/api")
	var apiCtrl APIController
	api.Use(apiCtrl.checkAPIAuth)
	NewResellerAdminController(api.Group("/admin/resellers"), svc)
	NewResellerPortalController(g, svc)

	return engine, svc, db
}

func fetchCSRF(t *testing.T, engine *gin.Engine, cookies []*http.Cookie) (string, []*http.Cookie) {
	t.Helper()
	rec := doJSONReqWithCSRF(engine, http.MethodGet, "/test-csrf", nil, cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("fetch csrf failed: %d", rec.Code)
	}
	var out struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if len(rec.Result().Cookies()) > 0 {
		return out.Token, rec.Result().Cookies()
	}
	return out.Token, cookies
}

func doJSONReq(engine *gin.Engine, method, path string, body any, cookies []*http.Cookie) *httptest.ResponseRecorder {
	return doJSONReqWithCSRF(engine, method, path, body, cookies, "")
}

func doJSONReqWithCSRF(engine *gin.Engine, method, path string, body any, cookies []*http.Cookie, csrf string) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

func TestResellerHTTPAuthBoundaryAndIsolation(t *testing.T) {
	engine, svc, _ := setupResellerControllerTest(t)
	adminMeta := service.AuditMeta{ActorType: service.ActorAdmin, ActorID: 1}

	r1, err := svc.CreateReseller(service.ResellerCreateInput{
		Username:           "http_r1",
		Password:           "StrongPass!123",
		AllowedInbounds:    []int{1},
		BaseClientFeeCents: 100,
	}, adminMeta)
	if err != nil {
		t.Fatalf("create r1: %v", err)
	}
	r2, err := svc.CreateReseller(service.ResellerCreateInput{
		Username:        "http_r2",
		Password:        "StrongPass!123",
		AllowedInbounds: []int{1},
	}, adminMeta)
	if err != nil {
		t.Fatalf("create r2: %v", err)
	}
	if _, err := svc.AdjustBalance(r1.Id, service.BalanceAdjustmentInput{DeltaCents: 500, Kind: service.LedgerKindTopup, Description: "topup"}, adminMeta); err != nil {
		t.Fatalf("topup r1: %v", err)
	}

	// Reseller 1 login (CSRF verified).
	csrf1, ck1 := fetchCSRF(t, engine, nil)
	login1 := doJSONReqWithCSRF(engine, http.MethodPost, "/reseller/api/login", map[string]any{"username": "http_r1", "password": "StrongPass!123"}, ck1, csrf1)
	if login1.Code != http.StatusOK {
		t.Fatalf("r1 login failed: %d %s", login1.Code, login1.Body.String())
	}
	r1Cookies := login1.Result().Cookies()
	r1CSRF, r1Cookies := fetchCSRF(t, engine, r1Cookies)

	// Reseller 2 login (CSRF verified).
	csrf2, ck2 := fetchCSRF(t, engine, nil)
	login2 := doJSONReqWithCSRF(engine, http.MethodPost, "/reseller/api/login", map[string]any{"username": "http_r2", "password": "StrongPass!123"}, ck2, csrf2)
	if login2.Code != http.StatusOK {
		t.Fatalf("r2 login failed: %d %s", login2.Code, login2.Body.String())
	}
	r2Cookies := login2.Result().Cookies()

	// 1. Structural isolation: reseller cookie MUST NOT access Super Admin endpoints.
	adminProbe := doJSONReq(engine, http.MethodGet, "/panel/api/admin/resellers", nil, r1Cookies)
	if adminProbe.Code != http.StatusUnauthorized && adminProbe.Code != http.StatusForbidden {
		t.Fatalf("reseller cookie bypassed admin auth: status=%d", adminProbe.Code)
	}

	// 2. Forged resellerId / price / balanceCents MUST be ignored (server debits 100 from r1).
	createResp := doJSONReqWithCSRF(engine, http.MethodPost, "/reseller/api/clients", map[string]any{
		"email":          "forged@test",
		"inboundIds":     []int{1},
		"quotaGB":        1,
		"months":         1,
		"resellerId":     r2.Id,
		"price":          0,
		"balanceCents":   999999,
		"idempotencyKey": "http-create-1",
	}, r1Cookies, r1CSRF)
	if createResp.Code != http.StatusCreated && createResp.Code != http.StatusAccepted {
		t.Fatalf("create client failed: %d %s", createResp.Code, createResp.Body.String())
	}
	r1After, _ := svc.GetReseller(r1.Id)
	if r1After.BalanceCents != 400 {
		t.Fatalf("expected server-computed debit to leave 400, got %d", r1After.BalanceCents)
	}
	var created struct {
		Obj struct {
			Client struct {
				ClientID int `json:"clientId"`
			} `json:"client"`
			RuntimeSync string `json:"runtimeSync"`
		} `json:"obj"`
	}
	_ = json.Unmarshal(createResp.Body.Bytes(), &created)
	if created.Obj.RuntimeSync != service.RuntimeSyncQueued {
		t.Fatalf("expected honest runtimeSync=queued when Xray stopped, got %q", created.Obj.RuntimeSync)
	}

	// 3. Cross-reseller access returns 404 (no existence leak).
	crossGet := doJSONReq(engine, http.MethodGet, "/reseller/api/clients/"+itoa(created.Obj.Client.ClientID), nil, r2Cookies)
	if crossGet.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on cross-reseller GET, got %d", crossGet.Code)
	}

	// 4. Suspended reseller's EXISTING cookie is revoked immediately.
	if err := svc.SuspendReseller(r1.Id, "policy", adminMeta); err != nil {
		t.Fatalf("suspend r1: %v", err)
	}
	afterSuspend := doJSONReq(engine, http.MethodGet, "/reseller/api/me", nil, r1Cookies)
	if afterSuspend.Code != http.StatusUnauthorized {
		t.Fatalf("expected suspended reseller cookie revoked (401), got %d", afterSuspend.Code)
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
