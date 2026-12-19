package controller

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/smartdirect"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

const netHelperSocketPath = "/run/firehawk-vpn/net-helper.sock"

// BrandingController manages shop branding, live subscription preview metadata,
// domain records, and scoped SSL helper dispatch under /panel/api/admin/branding.
type BrandingController struct {
	settingService service.SettingService
}

func NewBrandingController(g *gin.RouterGroup) *BrandingController {
	c := &BrandingController{}
	g.GET("", c.get)
	g.PUT("/shop", c.saveShop)
	g.PUT("/domains", c.saveDomains)
	g.POST("/ssl/issue", c.issueSSL)
	return c
}

func isNetHelperAvailable() bool {
	info, err := os.Stat(netHelperSocketPath)
	return err == nil && info.Mode()&os.ModeSocket != 0
}

func (a *BrandingController) get(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2500*time.Millisecond)
	defer cancel()
	publicIP := smartdirect.DetectPublicIPv4(ctx)

	panelCert, _ := a.settingService.GetCertFile()
	panelKey, _ := a.settingService.GetKeyFile()
	subCert, _ := a.settingService.GetSubCertFile()
	subKey, _ := a.settingService.GetSubKeyFile()

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"obj": gin.H{
			"publicIp":           publicIP,
			"branding":           a.settingService.GetShopBranding(),
			"domains":            a.settingService.GetBrandDomains(),
			"panelCert":          service.InspectCertFiles(panelCert, panelKey),
			"subCert":            service.InspectCertFiles(subCert, subKey),
			"sslHelperAvailable": isNetHelperAvailable(),
		},
	})
}

func (a *BrandingController) saveShop(c *gin.Context) {
	var in service.ShopBranding
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid request body"})
		return
	}
	saved, err := a.settingService.SaveShopBranding(in)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": err.Error()})
		return
	}
	service.InvalidateSubData()
	c.JSON(http.StatusOK, gin.H{"success": true, "msg": "Shop branding saved", "obj": saved})
}

func (a *BrandingController) saveDomains(c *gin.Context) {
	var in service.BrandDomains
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid request body"})
		return
	}
	saved, err := a.settingService.SaveBrandDomains(in)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "msg": "Domains saved", "obj": saved})
}

func (a *BrandingController) issueSSL(c *gin.Context) {
	var req struct {
		Role   string `json:"role"` // panel | sub | reseller
		Domain string `json:"domain"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid request body"})
		return
	}
	role := strings.ToLower(strings.TrimSpace(req.Role))
	if role != "panel" && role != "sub" && role != "reseller" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "role must be panel, sub, or reseller"})
		return
	}
	domain, err := service.ValidateDomainName(req.Domain)
	if err != nil || domain == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "valid domain or IP is required"})
		return
	}
	if !isNetHelperAvailable() {
		c.JSON(http.StatusConflict, gin.H{
			"success": false,
			"msg":     fmt.Sprintf("Privileged SSL helper (%s) is not installed on this server yet. Run `sudo firehawk-vpn-cli ssl` in SSH to issue a certificate for %s.", netHelperSocketPath, domain),
		})
		return
	}

	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(c.Request.Context(), "unix", netHelperSocketPath)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "msg": "failed to connect to SSL helper: " + err.Error()})
		return
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(90 * time.Second))

	payload, _ := json.Marshal(map[string]string{
		"action": "issue",
		"role":   role,
		"domain": domain,
	})
	if _, err := conn.Write(append(payload, '\n')); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "msg": "failed to send request to SSL helper"})
		return
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "msg": "failed to read response from SSL helper"})
		return
	}
	var resp struct {
		OK     bool   `json:"ok"`
		Output string `json:"output"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "msg": "invalid response from SSL helper"})
		return
	}
	if !resp.OK {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": resp.Error, "obj": gin.H{"output": resp.Output}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "msg": "SSL certificate issued", "obj": gin.H{"output": resp.Output}})
}
