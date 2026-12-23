package controller

import (
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func AdminUpdateUserEmail(c *gin.Context) {
	if c.GetInt("role") != common.RoleRootUser {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("You do not have permission to perform this action."), nil)
		return
	}
	userID, err := strconv.Atoi(c.Param("id"))
	var request service.AdminUserEmailContext
	if err != nil || userID <= 0 || userID == c.GetInt("id") || common.DecodeJson(c.Request.Body, &request) != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	request.UserID = userID
	request.CurrentEmail = model.NormalizeEmail(request.CurrentEmail)
	request.Email, err = service.ValidateAccountEmail(request.Email)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	authorization := requireAdminUserProof(c, service.VerificationScopeAdminUserEmailUpdate, request)
	if authorization == nil {
		return
	}
	user, err := model.AdminSetUserEmail(authorization.AuthSessionIdentity, userID, request.CurrentEmail, request.Email)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	cacheRefreshPending := model.PublishUserAuthCache(userID) != nil
	lang := service.AccountMailLanguage(c, userID)
	notificationFailed := false
	if request.CurrentEmail != "" {
		notificationFailed = service.NotifyAccountSecurityChange(lang, request.CurrentEmail, i18n.MsgSecurityEventEmailChanged) != nil
	}
	if service.NotifyAccountSecurityChange(lang, user.Email, i18n.MsgSecurityEventAdminEmailUpdated) != nil {
		notificationFailed = true
	}
	recordManageAuditFor(c, userID, "user.email_update", map[string]any{
		"verification_method": authorization.Method,
		"username":            user.Username, "old_email": request.CurrentEmail, "email": user.Email,
		"cache_refresh_pending": cacheRefreshPending, "notification_failed": notificationFailed,
	})
	common.ApiSuccess(c, gin.H{"email": user.Email, "cache_refresh_pending": cacheRefreshPending, "notification_failed": notificationFailed})
}
