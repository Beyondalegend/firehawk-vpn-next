package controller

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

const (
	tunHelperSocketPath = "/run/firehawk-vpn/tun-helper.sock"
	overTunSettingKey   = "overtunLinksJson"
)

// TunnelLink describes an Iran <-> Foreign tunnel entry managed by Over-Tun.
type TunnelLink struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Mode         string `json:"mode"` // frp | ssh
	BridgeHost   string `json:"bridgeHost"`
	ForeignHost  string `json:"foreignHost"`
	SSHPort      int    `json:"sshPort"`
	TunnelPort   int    `json:"tunnelPort"`
	ForwardPorts string `json:"forwardPorts"`
	Enabled      bool   `json:"enabled"`
	Status       string `json:"status"`
	LastMessage  string `json:"lastMessage,omitempty"`
	UpdatedAt    int64  `json:"updatedAt"`
}

// OverTunController provides native Over-Tun control-plane endpoints under
// /panel/api/admin/overtun. Privileged tunnel commands are delegated solely to
// the scoped root helper socket (/run/firehawk-vpn/tun-helper.sock).
type OverTunController struct {
	settingService service.SettingService
}

func NewOverTunController(g *gin.RouterGroup) *OverTunController {
	c := &OverTunController{}
	g.GET("", c.list)
	g.POST("/links", c.upsert)
	g.DELETE("/links/:id", c.remove)
	g.POST("/action", c.action)
	g.POST("/deploy", c.deploy)
	return c
}

func isTunHelperAvailable() bool {
	info, err := os.Stat(tunHelperSocketPath)
	return err == nil && info.Mode()&os.ModeSocket != 0
}

func (a *OverTunController) loadLinks() []TunnelLink {
	all, err := a.settingService.GetAllSetting()
	_ = all
	if err != nil {
		return []TunnelLink{}
	}
	raw, err := a.settingService.GetRawSetting(overTunSettingKey)
	if err != nil || strings.TrimSpace(raw) == "" {
		return []TunnelLink{}
	}
	var links []TunnelLink
	if err := json.Unmarshal([]byte(raw), &links); err != nil {
		return []TunnelLink{}
	}
	return links
}

func (a *OverTunController) saveLinks(links []TunnelLink) error {
	b, err := json.Marshal(links)
	if err != nil {
		return err
	}
	return a.settingService.SaveRawSetting(overTunSettingKey, string(b))
}

func (a *OverTunController) list(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"obj": gin.H{
			"helperAvailable": isTunHelperAvailable(),
			"socketPath":      tunHelperSocketPath,
			"links":           a.loadLinks(),
		},
	})
}

func (a *OverTunController) upsert(c *gin.Context) {
	var in TunnelLink
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid request body"})
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 64 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "name is required (max 64 chars)"})
		return
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode != "frp" && mode != "ssh" {
		mode = "frp"
	}
	in.Mode = mode
	bridge, err := service.ValidateDomainName(in.BridgeHost)
	if err != nil || bridge == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "valid bridge host/IP is required"})
		return
	}
	foreign, err := service.ValidateDomainName(in.ForeignHost)
	if err != nil || foreign == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "valid foreign host/IP is required"})
		return
	}
	in.BridgeHost = bridge
	in.ForeignHost = foreign
	if in.SSHPort <= 0 || in.SSHPort > 65535 {
		in.SSHPort = 22
	}
	if in.TunnelPort <= 0 || in.TunnelPort > 65535 {
		in.TunnelPort = 7000
	}
	in.ForwardPorts = strings.TrimSpace(in.ForwardPorts)
	in.UpdatedAt = time.Now().UnixMilli()

	links := a.loadLinks()
	if in.ID == "" {
		var buf [6]byte
		_, _ = rand.Read(buf[:])
		in.ID = "tun-" + hex.EncodeToString(buf[:])
		in.Status = "configured"
		links = append(links, in)
	} else {
		found := false
		for i := range links {
			if links[i].ID == in.ID {
				in.Status = links[i].Status
				links[i] = in
				found = true
				break
			}
		}
		if !found {
			links = append(links, in)
		}
	}

	if err := a.saveLinks(links); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "msg": "Tunnel saved", "obj": in})
}

func (a *OverTunController) remove(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	links := a.loadLinks()
	out := make([]TunnelLink, 0, len(links))
	for _, l := range links {
		if l.ID != id {
			out = append(out, l)
		}
	}
	if err := a.saveLinks(out); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "msg": "Tunnel removed"})
}

func (a *OverTunController) action(c *gin.Context) {
	var req struct {
		ID     string `json:"id"`
		Action string `json:"action"` // probe | status | stop | rollback
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid request body"})
		return
	}
	act := strings.ToLower(strings.TrimSpace(req.Action))
	if act != "probe" && act != "status" && act != "stop" && act != "rollback" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "action must be probe, status, stop, or rollback"})
		return
	}
	if !isTunHelperAvailable() {
		c.JSON(http.StatusConflict, gin.H{
			"success": false,
			"msg":     fmt.Sprintf("Scoped Over-Tun helper (%s) is not enabled on this server yet. Install/start firehawk-tun-helper.service to execute tunnel operations safely outside the non-root web process.", tunHelperSocketPath),
		})
		return
	}

	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(c.Request.Context(), "unix", tunHelperSocketPath)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "msg": "failed to reach Over-Tun helper: " + err.Error()})
		return
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))

	payload, _ := json.Marshal(map[string]string{"action": act, "id": req.ID})
	if _, err := conn.Write(append(payload, '\n')); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "msg": "failed to send helper request"})
		return
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "msg": "failed to read helper response"})
		return
	}
	var resp struct {
		OK     bool   `json:"ok"`
		Output string `json:"output"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "msg": "invalid helper response"})
		return
	}
	if !resp.OK {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": resp.Error, "obj": gin.H{"output": resp.Output}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": gin.H{"output": resp.Output}})
}

// deploy installs FRPS locally and deploys FRPC to the remote Iran bridge server
// over SSH via the scoped privileged helper. The SSH password is never logged or
// persisted anywhere.
func (a *OverTunController) deploy(c *gin.Context) {
	var req struct {
		Name         string `json:"name"`
		BridgeHost   string `json:"bridgeHost"`
		ForeignHost  string `json:"foreignHost"`
		SSHPort      int    `json:"sshPort"`
		SSHUser      string `json:"sshUser"`
		SSHPassword  string `json:"sshPassword"`
		TunnelPort   int    `json:"tunnelPort"`
		ForwardPorts string `json:"forwardPorts"`
		Token        string `json:"token"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid request body"})
		return
	}
	bridge, err := service.ValidateDomainName(req.BridgeHost)
	if err != nil || bridge == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "valid bridgeHost (Iran IP/domain) is required"})
		return
	}
	foreign, err := service.ValidateDomainName(req.ForeignHost)
	if err != nil || foreign == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "valid foreignHost (Foreign IP/domain) is required"})
		return
	}
	if req.SSHPort <= 0 || req.SSHPort > 65535 {
		req.SSHPort = 22
	}
	if strings.TrimSpace(req.SSHUser) == "" {
		req.SSHUser = "root"
	}
	if req.TunnelPort <= 0 || req.TunnelPort > 65535 {
		req.TunnelPort = 7000
	}
	if req.SSHPassword == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "sshPassword is required for automatic deployment"})
		return
	}
	if !isTunHelperAvailable() {
		c.JSON(http.StatusConflict, gin.H{
			"success": false,
			"msg":     "Auto-deploy helper is not enabled yet. Run `sudo firehawk-vpn-cli enable-helpers` on the Foreign server once to enable 1-click Iran ↔ Foreign setup.",
		})
		return
	}

	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(c.Request.Context(), "unix", tunHelperSocketPath)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "msg": "failed to reach Over-Tun helper: " + err.Error()})
		return
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(270 * time.Second))

	payload, _ := json.Marshal(map[string]any{
		"action":       "deploy-frp",
		"bridgeHost":   bridge,
		"foreignHost":  foreign,
		"sshPort":      req.SSHPort,
		"sshUser":      strings.TrimSpace(req.SSHUser),
		"sshPassword":  req.SSHPassword,
		"tunnelPort":   req.TunnelPort,
		"forwardPorts": strings.TrimSpace(req.ForwardPorts),
		"token":        strings.TrimSpace(req.Token),
	})
	if _, err := conn.Write(append(payload, '\n')); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "msg": "failed to send deploy request to helper"})
		return
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "msg": "failed to read deploy response from helper"})
		return
	}
	var resp struct {
		OK     bool   `json:"ok"`
		Output string `json:"output"`
		Error  string `json:"error"`
		Token  string `json:"token"`
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "msg": "invalid response from helper"})
		return
	}
	if !resp.OK {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": resp.Error, "obj": gin.H{"output": resp.Output}})
		return
	}

	// Persist profile metadata only (never sshPassword).
	var buf [6]byte
	_, _ = rand.Read(buf[:])
	saved := TunnelLink{
		ID:           "tun-" + hex.EncodeToString(buf[:]),
		Name:         strings.TrimSpace(req.Name),
		Mode:         "frp",
		BridgeHost:   bridge,
		ForeignHost:  foreign,
		SSHPort:      req.SSHPort,
		TunnelPort:   req.TunnelPort,
		ForwardPorts: strings.TrimSpace(req.ForwardPorts),
		Enabled:      true,
		Status:       "active",
		LastMessage:  "Deployed via auto-helper",
		UpdatedAt:    time.Now().UnixMilli(),
	}
	if saved.Name == "" {
		saved.Name = "Iran-" + bridge
	}
	links := a.loadLinks()
	links = append(links, saved)
	_ = a.saveLinks(links)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"msg":     "Iran <-> Foreign tunnel deployed successfully",
		"obj": gin.H{
			"output": resp.Output,
			"link":   saved,
		},
	})
}
