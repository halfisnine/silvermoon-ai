package model

import (
	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// AdminSetUserEmail changes only the email. The administrator's proof is
// consumed by the caller; identity, role, ownership and the original email are
// checked again while the transaction owns the email and account locks.
func AdminSetUserEmail(identity AuthSessionIdentity, userID int, currentEmail, email string) (*User, error) {
	if userID <= 0 || identity.UserID == userID || email == "" || email != NormalizeEmail(email) {
		return nil, ErrAuthFlowInvalid
	}
	var user User
	err := DB.Transaction(func(tx *gorm.DB) error {
		return withNormalizedEmailLock(tx, email, func(tx *gorm.DB) error {
			if err := ValidateAuthSessionWithTx(tx, identity); err != nil {
				return err
			}
			var operator User
			if err := tx.First(&operator, identity.UserID).Error; err != nil {
				return err
			}
			if operator.Role != common.RoleRootUser {
				return ErrAuthFlowInvalid
			}
			if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
				return err
			}
			if NormalizeEmail(user.Email) != NormalizeEmail(currentEmail) || NormalizeEmail(user.Email) == email {
				return ErrAccountBindingChanged
			}
			if err := ensureEmailAvailableWithTx(tx, email, userID); err != nil {
				return err
			}
			if err := tx.Model(&user).Update("email", email).Error; err != nil {
				return err
			}
			user.Email = email
			return nil
		})
	})
	return &user, err
}
