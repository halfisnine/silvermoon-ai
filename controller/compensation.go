package controller

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// These dashboard handlers reuse the existing session-only identity and role
// middleware. No API token, request body owner, or delayed log store grants funds.
func CompensationRead(c *gin.Context) {
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if !ok {
		common.ApiErrorStatus(c, http.StatusUnauthorized, common.NewMessage("a dashboard login session is required"))
		return
	}
	admin := c.GetBool("compensation_admin")
	filter := model.CompensationFilter{Page: 1, PageSize: 20, Keyword: c.Query("keyword"), Model: c.Query("model"), Method: c.Query("method")}
	for key, target := range map[string]*int{"page": &filter.Page, "page_size": &filter.PageSize} {
		if value, exists := c.GetQuery(key); exists {
			n, err := strconv.Atoi(value)
			if err != nil || n < 1 || n > 1000000 {
				compensationFailure(c, model.ErrMarketingInput)
				return
			}
			*target = n
		}
	}
	for key, target := range map[string]*int64{"starts_at": &filter.StartsAt, "ends_at": &filter.EndsAt} {
		if value, exists := c.GetQuery(key); exists {
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil || n < 0 {
				compensationFailure(c, model.ErrMarketingInput)
				return
			}
			*target = n
		}
	}
	var result any
	err := model.WithCompensationReadTransaction(c.Request.Context(), func(tx *gorm.DB) error {
		rule, err := model.ReadCompensationRule(tx)
		if err != nil {
			return err
		}
		switch c.Param("resource") {
		case "rule":
			if !admin {
				return model.ErrMarketingAccess
			}
			if err = model.AuthorizeCompensationRead(tx, identity.UserID, true); err != nil {
				return err
			}
			models := []string{}
			if err = tx.Model(&model.Ability{}).Where("enabled = ?", true).Distinct("model").Order("model").Pluck("model", &models).Error; err != nil {
				return err
			}
			if rule.Revision == 1 && len(rule.UnlimitedModels) == 0 {
				rule.UnlimitedModels = models
			}
			result = map[string]any{"rule": rule, "models": models}
		case "candidates":
			if admin {
				return model.ErrMarketingInput
			}
			result, err = model.ListCompensationCandidates(tx, identity.UserID, false, *rule, filter, common.GetTimestamp())
		case "requests":
			if !admin {
				return model.ErrMarketingAccess
			}
			result, err = model.ListCompensationCandidates(tx, identity.UserID, true, *rule, filter, common.GetTimestamp())
		case "records":
			result, err = model.ListCompensationRecords(tx, identity.UserID, admin, filter)
		case "operations":
			result, err = model.ReadCompensationOperation(tx, identity.UserID, admin, c.Param("key"))
		default:
			return model.ErrMarketingInput
		}
		return err
	})
	if err != nil {
		compensationFailure(c, err)
		return
	}
	common.ApiSuccess(c, result)
}

func CompensationWrite(c *gin.Context) {
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if !ok {
		common.ApiErrorStatus(c, http.StatusUnauthorized, common.NewMessage("a dashboard login session is required"))
		return
	}
	admin := c.GetBool("compensation_admin")
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 262145))
	if err != nil || len(body) > 262144 {
		compensationFailure(c, model.ErrMarketingInput)
		return
	}
	var input struct {
		model.CompensationClaimInput
		Rule             model.CompensationRule `json:"rule"`
		ExpectedRevision int64                  `json:"expected_revision"`
	}
	if err = common.Unmarshal(body, &input); err != nil {
		compensationFailure(c, model.ErrMarketingInput)
		return
	}
	var result any
	transaction := model.WithMarketingTransaction
	if c.Param("resource") == "preview" || (c.Param("resource") == "rule" && c.Param("action") == "preview") {
		transaction = model.WithCompensationReadTransaction
	}
	err = transaction(c.Request.Context(), func(tx *gorm.DB) error {
		switch c.Param("resource") {
		case "rule":
			if !admin {
				return model.ErrMarketingAccess
			}
			if c.Param("action") == "preview" {
				result, err = model.PreviewCompensationRule(tx, identity.UserID, input.Rule, common.GetTimestamp())
			} else if c.Request.Method == http.MethodPut {
				var rule *model.CompensationRule
				rule, err = model.SaveCompensationRule(tx, identity.UserID, input.Rule, input.ExpectedRevision, common.GetTimestamp())
				if err != nil {
					return err
				}
				models := []string{}
				if err = tx.Model(&model.Ability{}).Where("enabled = ?", true).Distinct("model").Order("model").Pluck("model", &models).Error; err != nil {
					return err
				}
				result = map[string]any{"rule": rule, "models": models}
			} else {
				return model.ErrMarketingInput
			}
		case "preview":
			result, err = model.CompensationPreview(tx, identity.UserID, admin, input.FundingIDs, common.GetTimestamp())
		case "claim":
			result, err = model.IssueCompensation(tx, identity.UserID, admin, input.CompensationClaimInput, common.GetTimestamp())
		default:
			return model.ErrMarketingInput
		}
		return err
	})
	if err != nil {
		compensationFailure(c, err)
		return
	}
	if operation, ok := result.(*model.CompensationOperationResult); ok {
		users := map[int]bool{}
		for _, item := range operation.Items {
			users[item.UserID] = true
		}
		for userID := range users {
			if cacheErr := model.InvalidateUserTokensCache(userID); cacheErr != nil {
				common.SysError("compensation committed; token cache refresh failed")
			}
		}
	}
	common.ApiSuccess(c, result)
}

func compensationFailure(c *gin.Context, err error) {
	// Only explicit domain rejection carries the safe-to-reconfirm marker.
	// Database/commit/connection failures remain uncertain and must be recovered
	// with the same durable operation key, never silently replaced by a new key.
	key := "Compensation could not be verified; check the original operation before retrying"
	status := http.StatusInternalServerError
	fields := gin.H{}
	switch {
	case errors.Is(err, model.ErrCompensationOperationConflict):
		key = "This compensation operation has different content; check its original result"
		status = http.StatusConflict
		fields["code"] = "COMPENSATION_OPERATION_CONFLICT"
	case errors.Is(err, model.ErrCompensationChanged):
		key = "Compensation conditions changed; refresh and confirm again"
		status = http.StatusConflict
	case errors.Is(err, model.ErrCompensationUnavailable):
		key = "This request is not available for compensation"
		status = http.StatusConflict
	case errors.Is(err, model.ErrCompensationPaused):
		key = "Self-service compensation is paused"
		status = http.StatusConflict
	case errors.Is(err, model.ErrMarketingInput), errors.Is(err, model.ErrMarketingAccess), errors.Is(err, model.ErrMarketingConflict), errors.Is(err, model.ErrMarketingReview), errors.Is(err, model.ErrMarketingOrigin):
		status, key = service.MarketingAdminError(err)
	case errors.Is(err, gorm.ErrRecordNotFound):
		key = "Compensation record was not found"
		status = http.StatusNotFound
	default:
		common.SysError("compensation operation could not be verified: " + err.Error())
	}
	if status < 500 && fields["code"] == nil && c.Param("resource") != "operations" {
		fields["code"] = "COMPENSATION_REJECTED"
	}
	common.ApiErrorStatus(c, status, common.NewMessage(key), fields)
}
