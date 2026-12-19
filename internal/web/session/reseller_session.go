package session

import (
	"net/http"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

const (
	resellerUserKey  = "RESELLER_USER"
	resellerEpochKey = "RESELLER_EPOCH"
)

// SetLoginReseller stores an isolated reseller identity in the session.
// It clears the prior session first and never populates admin LOGIN_USER keys.
func SetLoginReseller(c *gin.Context, r *model.Reseller) error {
	if r == nil {
		return nil
	}
	s := sessions.Default(c)
	s.Clear()
	s.Set(resellerUserKey, r.Id)
	s.Set(resellerEpochKey, r.LoginEpoch)
	return s.Save()
}

// ClearResellerSession removes reseller identity keys from the session.
func ClearResellerSession(c *gin.Context) error {
	s := sessions.Default(c)
	s.Delete(resellerUserKey)
	s.Delete(resellerEpochKey)
	return s.Save()
}

// GetLoginReseller resolves the authenticated reseller and validates active status,
// expiry, and login_epoch on every request. Returns nil if missing, invalid, or revoked.
func GetLoginReseller(c *gin.Context) *model.Reseller {
	s := sessions.Default(c)
	obj := s.Get(resellerUserKey)
	if obj == nil {
		return nil
	}
	resellerID, ok := sessionUserID(obj)
	if !ok {
		_ = ClearResellerSession(c)
		return nil
	}
	r, err := getResellerByID(resellerID)
	if err != nil {
		_ = ClearResellerSession(c)
		return nil
	}
	if !sessionEpochMatches(s.Get(resellerEpochKey), r.LoginEpoch) {
		_ = ClearResellerSession(c)
		return nil
	}
	if !r.Active {
		_ = ClearResellerSession(c)
		return nil
	}
	if r.ExpiryTime > 0 && r.ExpiryTime <= time.Now().UnixMilli() {
		_ = ClearResellerSession(c)
		return nil
	}
	return r
}

func IsResellerLogin(c *gin.Context) bool {
	return GetLoginReseller(c) != nil
}

func getResellerByID(id int) (*model.Reseller, error) {
	db := database.GetDB()
	if db == nil {
		return nil, http.ErrServerClosed
	}
	var r model.Reseller
	if err := db.Model(&model.Reseller{}).Where("id = ?", id).First(&r).Error; err != nil {
		return nil, err
	}
	return &r, nil
}
