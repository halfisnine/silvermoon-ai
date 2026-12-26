package controller

import (
	"errors"
	"fmt"
	"github.com/QuantumNous/new-api/service"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func manageUserQuota(c *gin.Context, req ManageRequest) {
	if req.OperationID != "" {
		manageRecordedUserQuota(c, req)
		return
	}
	action := "generic"
	params := model.AuditFields{
		"target_user_id":  req.Id,
		"mode":            req.Mode,
		"requested_quota": req.Value,
	}
	switch req.Mode {
	case "add":
		action = "user.quota_add"
	case "subtract":
		action = "user.quota_subtract"
	case "override":
		action = "user.quota_override"
	default:
		params["action"] = "add_quota"
		params["method"] = c.Request.Method
		params["route"] = c.FullPath()
	}
	success := false
	defer func() {
		content := auditContentEN(action, params)
		if !success {
			// Failed requests have no committed balance changes to render.
			content = "Failed user quota adjustment"
		}
		model.RecordOperationAuditLog(c.GetInt("id"), c.GetInt("role"), content, c.ClientIP(), action, params,
			auditOperatorInfo(c), &model.AuditRequestInfo{
				Method: c.Request.Method, Route: c.FullPath(), Status: c.Writer.Status(), Success: success,
			}, c)
		markAuditLogged(c)
	}()

	adjustment, err := model.AdjustUserQuota(req.Id, c.GetInt("role"), req.Mode, req.Value)
	if err != nil {
		switch {
		case errors.Is(err, model.ErrInvalidUserQuotaAdjustment):
			params["failure_reason"] = "invalid_parameters"
			if (req.Mode == "add" || req.Mode == "subtract") && req.Value <= 0 {
				common.ApiErrorT(c, "Quota change amount cannot be zero")
			} else {
				common.ApiErrorT(c, "Invalid parameters")
			}
		case errors.Is(err, model.ErrUserQuotaPermission):
			params["failure_reason"] = "permission_denied"
			common.ApiErrorT(c, "No permission to update users of same or higher permission level")
		case errors.Is(err, gorm.ErrRecordNotFound):
			params["failure_reason"] = "target_not_found"
			common.ApiErrorT(c, "User does not exist")
		case errors.Is(err, model.ErrWalletQuotaLimitExceeded):
			params["failure_reason"] = "quota_limit_exceeded"
			common.ApiError(c, err)
		case errors.Is(err, model.ErrMarketingBalanceEdit):
			params["failure_reason"] = "recorded_funding_required"
			common.ApiError(c, err)
		default:
			params["failure_reason"] = "database_error"
			common.ApiError(c, err)
		}
		return
	}

	params["target_username"] = adjustment.Username
	params["from"] = adjustment.Before
	params["to"] = adjustment.After
	if req.Mode != "override" {
		params["quota"] = req.Value
	}
	success = true
	operation := model.AuditOperation{Action: action, Params: params}
	model.RecordLogWithAdminInfo(adjustment.UserID, model.LogTypeTopup,
		auditContentEN(action, params), auditOperatorInfo(c), &operation, c)
	c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
}

// Project a saved operation through its frozen rates rather than current options.
func adminBalanceResponse(adjustment *model.AdminBalanceAdjustment) (gin.H, error) {
	data := gin.H{"operation_id": adjustment.OperationID, "currency": adjustment.Money.Currency, "username": adjustment.Username, "mode": adjustment.Mode, "reason": adjustment.Reason, "replayed": adjustment.Replayed, "recorded_at": adjustment.RecordedAt}
	for key, value := range map[string]int64{"before": adjustment.Before, "after": adjustment.After, "delta": adjustment.Delta} {
		amount, err := adjustment.Money.DisplayAmount(value)
		if err != nil {
			return nil, err
		}
		data[key] = amount
	}
	return data, nil
}

func GetAdminBalanceAdjustmentPreview(c *gin.Context) {
	userID, err := strconv.Atoi(c.Param("id"))
	if err != nil || userID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if c.GetBool("use_access_token") {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("You do not have permission to perform this action."))
		return
	}
	user, revision, err := model.ReadAdminBalanceSnapshot(c.GetInt("id"), userID)
	if err != nil {
		writeAdminBalanceError(c, err)
		return
	}
	amount := c.Query("amount")
	if amount == "" {
		amount = "0"
	}
	money, err := service.AdminBalanceMoney(amount)
	if err != nil {
		common.ApiErrorT(c, "Invalid wallet amount or currency settings")
		return
	}
	adjustment := &model.AdminBalanceAdjustment{Before: int64(user.Quota), After: int64(user.Quota), Money: *money, Username: user.Username}
	if c.Query("amount") != "" {
		adjustment, err = model.CalculateAdminBalanceAdjustment(int64(user.Quota), c.Query("mode"), *money)
		if err != nil {
			writeAdminBalanceError(c, err)
			return
		}
		adjustment.Username = user.Username
	}
	data, err := adminBalanceResponse(adjustment)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	data["snapshot"] = fmt.Sprintf("%d:%d", user.Quota, revision)
	data["conversion_key"], err = money.ConversionKey()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, data)
}

func writeAdminBalanceError(c *gin.Context, err error) {
	status := http.StatusBadRequest
	message := error(common.NewMessage("Invalid wallet amount or currency settings"))
	code := "ADMIN_BALANCE_REJECTED"
	switch {
	case errors.Is(err, model.ErrMarketingAccess), errors.Is(err, model.ErrUserQuotaPermission):
		status = http.StatusForbidden
		message = common.NewMessage("No permission to update users of same or higher permission level")
	case errors.Is(err, gorm.ErrRecordNotFound):
		status = http.StatusNotFound
		message = common.NewMessage("User does not exist")
	case errors.Is(err, model.ErrAdminBalanceChanged), errors.Is(err, model.ErrAdminBalanceOperationConflict), errors.Is(err, model.ErrAdminBalanceCurrencyChanged):
		status = http.StatusConflict
		message = err
	case errors.Is(err, model.ErrWalletQuotaLimitExceeded):
		message = common.NewMessage("The adjusted balance is outside the wallet limit.")
	case errors.Is(err, model.ErrInvalidUserQuotaAdjustment), errors.Is(err, model.ErrMarketingInput):
	default:
		status = http.StatusServiceUnavailable
		message = common.NewMessage("Adjustment status is unknown. Retry the same operation.")
		code = "ADMIN_BALANCE_UNKNOWN"
	}
	common.ApiErrorStatus(c, status, message, gin.H{"code": code})
}

func manageRecordedUserQuota(c *gin.Context, req ManageRequest) {
	success := false
	params := model.AuditFields{"target_user_id": req.Id, "mode": req.Mode}
	defer func() {
		content := "Failed administrator balance adjustment"
		if success {
			content = auditContentEN("user.balance_adjustment", params)
		}
		model.RecordOperationAuditLog(c.GetInt("id"), c.GetInt("role"), content, c.ClientIP(), "user.balance_adjustment", params, auditOperatorInfo(c), &model.AuditRequestInfo{Method: c.Request.Method, Route: c.FullPath(), Status: c.Writer.Status(), Success: success}, c)
		markAuditLogged(c)
	}()
	if c.GetBool("use_access_token") {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("You do not have permission to perform this action."))
		return
	}
	input := model.AdminBalanceAdjustmentInput{ActorID: c.GetInt("id"), UserID: req.Id, OperationID: req.OperationID, Mode: req.Mode, Amount: req.Amount, Currency: req.Currency, ConversionKey: req.ConversionKey, Reason: strings.TrimSpace(req.Reason), ExpectedSnapshot: req.ExpectedSnapshot}
	// A replay must still work if rates changed or are temporarily invalid.
	money, _ := service.AdminBalanceMoney(req.Amount)
	var adjustment *model.AdminBalanceAdjustment
	err := model.WithMarketingTransaction(c.Request.Context(), func(tx *gorm.DB) error {
		var err error
		adjustment, err = model.RecordAdminBalanceAdjustment(tx, input, money, common.GetTimestamp())
		return err
	})
	if err != nil {
		params["failure_reason"] = "adjustment_rejected"
		writeAdminBalanceError(c, err)
		return
	}
	success = true
	cacheRefreshPending := model.RefreshMarketingMaintenanceCaches(req.Id) != nil
	data, err := adminBalanceResponse(adjustment)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	data["cache_refresh_pending"] = cacheRefreshPending
	for key, value := range data {
		params[key] = value
	}
	common.ApiSuccess(c, data)
}
