package user

import (
	"errors"
	"time"

	"gorm.io/gorm"

	"auth/model"
)

// PasswordResetTokenCreate 创建密码重置令牌
func PasswordResetTokenCreate(user *model.UserModel, ttl time.Duration) (string, error) {
	if user == nil {
		return "", ErrUserNotFound
	}

	if ttl <= 0 {
		ttl = 30 * time.Minute
	}

	db := model.GetDB()
	now := time.Now()
	token, err := newAccessToken()
	if err != nil {
		return "", err
	}

	resetToken := &model.PasswordResetTokenModel{
		UserID:    user.ID,
		Email:     user.Email,
		ExpiredAt: now.Add(ttl),
	}
	resetToken.ID = hashAccessToken(token)
	resetToken.CreatedAt = now
	resetToken.UpdatedAt = now

	if err := db.Where("user_id = ?", user.ID).Delete(&model.PasswordResetTokenModel{}).Error; err != nil {
		return "", err
	}

	if err := db.Create(resetToken).Error; err != nil {
		return "", err
	}

	return token, nil
}

func PasswordResetTokenCleanupExpired() error {
	return model.GetDB().Unscoped().Where("expired_at < ?", time.Now()).Delete(&model.PasswordResetTokenModel{}).Error
}

// PasswordResetConfirm 使用令牌重置密码
func PasswordResetConfirm(token, newPassword string) (*model.UserModel, error) {
	if token == "" || newPassword == "" {
		return nil, ErrInvalidCredentials
	}

	db := model.GetDB()
	var resetToken model.PasswordResetTokenModel
	if err := db.Where("id = ?", hashAccessToken(token)).First(&resetToken).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrInvalidToken
		}
		return nil, err
	}
	if resetToken.UsedAt != nil {
		return nil, ErrInvalidToken
	}
	if !resetToken.ExpiredAt.After(time.Now()) {
		return nil, ErrTokenExpired
	}
	hashedPassword, err := HashPassword(newPassword)
	if err != nil {
		return nil, err
	}

	var user model.UserModel
	err = db.Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		result := tx.Model(&model.PasswordResetTokenModel{}).
			Where("id = ? AND used_at IS NULL AND expired_at > ?", resetToken.ID, now).
			Update("used_at", now)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrInvalidToken
		}

		if err := tx.Where("id = ?", resetToken.UserID).First(&user).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrUserNotFound
			}
			return err
		}

		if user.Disabled {
			return ErrAccountDisabled
		}

		if err := tx.Model(&user).Updates(map[string]interface{}{
			"password":   hashedPassword,
			"updated_at": now,
		}).Error; err != nil {
			return err
		}

		return revokeAllUserTokensTx(tx, user.ID)
	})

	if err != nil {
		return nil, err
	}

	return &user, nil
}
