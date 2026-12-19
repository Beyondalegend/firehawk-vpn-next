package controller

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/smartdirect"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"github.com/mhsanaei/3x-ui/v3/internal/web/session"
)

// SmartDirectController exposes native one-click Smart Direct scanning and
// provisioning under /panel/api/admin/smart-direct (Super Admin + CSRF protected).
type SmartDirectController struct {
	inboundService service.InboundService
	settingService service.SettingService
	xrayService    service.XrayService
}

func NewSmartDirectController(g *gin.RouterGroup) *SmartDirectController {
	c := &SmartDirectController{}
	g.GET("/status", c.status)
	g.POST("/scan", c.scan)
	g.POST("/apply", c.apply)
	return c
}

func (a *SmartDirectController) usedInboundPorts() map[int]bool {
	used := make(map[int]bool)
	inbounds, err := a.inboundService.GetAllInbounds()
	if err != nil {
		return used
	}
	for _, in := range inbounds {
		if in != nil && in.Port > 0 {
			used[in.Port] = true
		}
	}
	return used
}

func (a *SmartDirectController) buildSubURL(c *gin.Context, subID, serverHost string) string {
	subURI, _ := a.settingService.GetSubURI()
	if strings.TrimSpace(subURI) != "" {
		base := strings.TrimRight(subURI, "/") + "/"
		return base + subID
	}
	subPath, _ := a.settingService.GetSubPath()
	if subPath == "" {
		subPath = "/sub/"
	}
	if !strings.HasPrefix(subPath, "/") {
		subPath = "/" + subPath
	}
	if !strings.HasSuffix(subPath, "/") {
		subPath += "/"
	}
	subPort, _ := a.settingService.GetSubPort()
	if subPort <= 0 {
		subPort = 2096
	}
	subDomain, _ := a.settingService.GetSubDomain()
	host := strings.TrimSpace(subDomain)
	if host == "" {
		host = strings.TrimSpace(serverHost)
	}
	if host == "" {
		host = c.Request.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
	}
	scheme := "http"
	if cert, _ := a.settingService.GetSubCertFile(); strings.TrimSpace(cert) != "" {
		scheme = "https"
	} else if c.Request.TLS != nil {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s:%d%s%s", scheme, host, subPort, subPath, subID)
}

func (a *SmartDirectController) status(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	publicIP := smartdirect.DetectPublicIPv4(ctx)
	suggestedPort := smartdirect.SuggestFreePort(a.usedInboundPorts())
	bbr := smartdirect.ReadTCPCongestion()
	webCert, _ := a.settingService.GetCertFile()
	webKey, _ := a.settingService.GetKeyFile()
	hasTLS := strings.TrimSpace(webCert) != "" && strings.TrimSpace(webKey) != ""

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"obj": gin.H{
			"publicIp":      publicIP,
			"suggestedPort": suggestedPort,
			"tcpCongestion": bbr,
			"hasPanelTls":   hasTLS,
			"defaultSnis":   smartdirect.DefaultSNIs,
			"profiles":      smartdirect.Profiles(),
		},
	})
}

func (a *SmartDirectController) scan(c *gin.Context) {
	var body struct {
		CustomSNI string `json:"customSni"`
	}
	_ = c.ShouldBindJSON(&body)

	ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
	defer cancel()

	results, bestSNI := smartdirect.ScanSNIs(ctx, body.CustomSNI, 3*time.Second)
	publicIP := smartdirect.DetectPublicIPv4(ctx)
	suggestedPort := smartdirect.SuggestFreePort(a.usedInboundPorts())

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"obj": gin.H{
			"publicIp":      publicIP,
			"suggestedPort": suggestedPort,
			"tcpCongestion": smartdirect.ReadTCPCongestion(),
			"bestSni":       bestSNI,
			"results":       results,
		},
	})
}

func (a *SmartDirectController) apply(c *gin.Context) {
	var req smartdirect.ApplyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid request body"})
		return
	}

	if req.Port <= 0 {
		req.Port = smartdirect.SuggestFreePort(a.usedInboundPorts())
	}

	if strings.TrimSpace(req.ServerHost) == "" {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
		req.ServerHost = smartdirect.DetectPublicIPv4(ctx)
		cancel()
		if req.ServerHost == "" {
			host := c.Request.Host
			if h, _, err := net.SplitHostPort(host); err == nil {
				host = h
			}
			req.ServerHost = host
		}
	}

	if req.ProfileID == "vless-ws-tls" {
		certFile, _ := a.settingService.GetCertFile()
		keyFile, _ := a.settingService.GetKeyFile()
		req.CertFile = strings.TrimSpace(certFile)
		req.KeyFile = strings.TrimSpace(keyFile)
	}

	built, err := smartdirect.BuildInboundAndLink(req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": err.Error()})
		return
	}

	if u := session.GetLoginUser(c); u != nil {
		built.Inbound.UserId = u.Id
	}

	created, needRestart, err := a.inboundService.AddInbound(built.Inbound)
	if err != nil {
		logger.Warning("smart-direct AddInbound failed:", err)
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": err.Error()})
		return
	}
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}

	subURL := a.buildSubURL(c, built.SubID, req.ServerHost)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"msg":     "Smart Direct inbound created",
		"obj": gin.H{
			"inboundId":    created.Id,
			"tag":          created.Tag,
			"remark":       created.Remark,
			"protocol":     string(created.Protocol),
			"transport":    built.Profile.Transport,
			"security":     built.Profile.Security,
			"tlsMode":      built.TLSMode,
			"port":         created.Port,
			"sni":          built.SNI,
			"clientEmail":  built.ClientEmail,
			"subId":        built.SubID,
			"subUrl":       subURL,
			"shareLink":    built.ShareLink,
			"publicKey":    built.PublicKey,
			"shortId":      built.ShortID,
			"needsRestart": needRestart,
		},
	})
}
