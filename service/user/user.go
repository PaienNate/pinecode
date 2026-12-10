package user

import (
	"errors"
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm"

	"auth/model"
	"auth/utils"
)

// validateUsername 验证用户名格式
// 规则：
// - 允许 ASCII 数字(0-9)、英文字母(a-zA-Z)、汉字、下划线(_)、连字符(-)
// - 连字符不能在开头或结尾
// - 不允许 emoji、其他特殊符号、空格等
// - 纯数字：至少4位
// - 纯汉字：至少2位
// - 纯英文：至少3位
// - 混合类型：至少3位
func validateUsername(username string) bool {
	if username == "" {
		return false
	}

	runes := []rune(username)
	length := len(runes)

	// 连字符不能在开头或结尾
	if runes[0] == '-' || runes[length-1] == '-' {
		return false
	}

	var digitCount, letterCount, hanziCount, specialCount int

	for _, r := range runes {
		switch {
		case r >= '0' && r <= '9':
			// ASCII 数字
			digitCount++
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			// ASCII 英文字母
			letterCount++
		case unicode.Is(unicode.Han, r):
			// 汉字
			hanziCount++
		case r == '_' || r == '-':
			// 下划线、连字符
			specialCount++
		default:
			// 其他字符（emoji、特殊符号等）直接拒绝
			return false
		}
	}

	totalValid := digitCount + letterCount + hanziCount + specialCount

	// 二次校验（理论上不会触发，因为上面已经 return false）
	if totalValid != length {
		return false
	}

	// 纯数字：至少4位
	if digitCount == length && digitCount > 0 {
		return digitCount >= 4
	}

	// 纯汉字：至少2位
	if hanziCount == length && hanziCount > 0 {
		return hanziCount >= 2
	}

	// 纯英文：至少3位
	if letterCount == length && letterCount > 0 {
		return letterCount >= 3
	}

	// 混合类型：至少3位
	return length >= 3
}

// UserCreate 创建新用户
func UserCreate(username, password, nickname string) (*model.UserModel, error) {
	return UserCreateWithID("", username, password, nickname)
}

// UserCreateWithID 使用指定 ID 创建新用户
func UserCreateWithID(id, username, password, nickname string) (*model.UserModel, error) {
	return createUser(id, username, password, nickname, false)
}

// UserCreateAdmin creates a new administrator without promoting existing accounts.
func UserCreateAdmin(username, password string) (*model.UserModel, error) {
	return createUser("", username, password, "", true)
}

func createUser(id, username, password, nickname string, admin bool) (*model.UserModel, error) {
	db := model.GetDB()

	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return nil, ErrInvalidCredentials
	}

	// 验证用户名格式
	if !validateUsername(username) {
		return nil, ErrInvalidUsername
	}

	// 检查用户名是否已存在
	var existing model.UserModel
	if err := db.Where("username = ?", username).First(&existing).Error; err == nil {
		return nil, ErrUsernameTaken
	}

	nickname = strings.TrimSpace(nickname)

	hashedPassword, err := HashPassword(password)
	if err != nil {
		return nil, err
	}

	if id == "" {
		id = utils.NewID()
	}

	now := time.Now()
	user := &model.UserModel{
		Nickname: nickname,
		Username: username,
		Password: hashedPassword,
		Disabled: false,
		IsAdmin:  admin,
	}
	user.ID = id
	user.CreatedAt = now
	user.UpdatedAt = now

	if err := db.Create(user).Error; err != nil {
		if isUniqueConstraintError(err) {
			return nil, ErrUsernameTaken
		}
		return nil, err
	}

	return user, nil
}

// ErrAlreadyInitialized 表示系统已存在用户，不能再执行首次初始化。
var ErrAlreadyInitialized = errors.New("system already initialized")

// UserCount 返回当前数据库中的用户总数。
func UserCount() (int64, error) {
	var count int64
	if err := model.GetDB().Model(&model.UserModel{}).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// UserBootstrap 仅在数据库无任何用户时原子创建首个账号（管理员）。
func UserBootstrap(username, password, nickname string) (*model.UserModel, error) {
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return nil, ErrInvalidCredentials
	}
	if !validateUsername(username) {
		return nil, ErrInvalidUsername
	}
	hashedPassword, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	nickname = strings.TrimSpace(nickname)
	now := time.Now()
	user := &model.UserModel{
		Nickname: nickname,
		Username: username,
		Password: hashedPassword,
		Disabled: false,
		IsAdmin:  true,
	}
	user.ID = utils.NewID()
	user.CreatedAt = now
	user.UpdatedAt = now

	err = model.GetDB().Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&model.UserModel{}).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return ErrAlreadyInitialized
		}
		if err := tx.Create(user).Error; err != nil {
			if isUniqueConstraintError(err) {
				return ErrUsernameTaken
			}
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return user, nil
}

// UserAuthenticate 验证用户登录，支持用户名或已绑定邮箱
func UserAuthenticate(identifier, password string) (*model.UserModel, error) {
	db := model.GetDB()
	identifier = strings.TrimSpace(identifier)
	email := NormalizeEmail(identifier)

	var user model.UserModel
	if err := db.Where("username = ? OR email_key = ? OR LOWER(email) = ?", identifier, email, email).First(&user).Error; err != nil {
		return nil, ErrInvalidCredentials
	}

	if !VerifyPassword(password, user.Password) {
		return nil, ErrInvalidCredentials
	}

	if user.Disabled {
		return nil, ErrAccountDisabled
	}

	return &user, nil
}

// UserGet 通过 ID 获取用户
func UserGet(id string) (*model.UserModel, error) {
	db := model.GetDB()

	var user model.UserModel
	if err := db.Where("id = ?", id).First(&user).Error; err != nil {
		return nil, ErrUserNotFound
	}
	return &user, nil
}

// UserGetByUsername 通过用户名获取用户
func UserGetByUsername(username string) (*model.UserModel, error) {
	db := model.GetDB()

	var user model.UserModel
	if err := db.Where("username = ?", username).First(&user).Error; err != nil {
		return nil, ErrUserNotFound
	}
	return &user, nil
}

// UserUpdatePassword 修改用户密码
func UserUpdatePassword(userID string, newPassword string) error {
	db := model.GetDB()

	if userID == "" || newPassword == "" {
		return ErrInvalidCredentials
	}

	hashedPassword, err := HashPassword(newPassword)
	if err != nil {
		return err
	}

	return db.Transaction(func(tx *gorm.DB) error {
		var user model.UserModel
		if err := tx.Where("id = ?", userID).First(&user).Error; err != nil {
			return ErrUserNotFound
		}

		if err := tx.Model(&user).Updates(map[string]interface{}{
			"password":   hashedPassword,
			"updated_at": time.Now(),
		}).Error; err != nil {
			return err
		}

		return revokeAllUserTokensTx(tx, userID)
	})
}

// UserUpdateInfo 更新用户信息
func UserUpdateInfo(userID string, nickname, avatar string) (*model.UserModel, error) {
	if avatar != "" && !utils.IsSafeHTTPURL(avatar) {
		return nil, ErrInvalidAvatarURL
	}
	db := model.GetDB()

	var user model.UserModel
	if err := db.Where("id = ?", userID).First(&user).Error; err != nil {
		return nil, ErrUserNotFound
	}

	updates := map[string]interface{}{
		"updated_at": time.Now(),
	}
	if nickname != "" {
		updates["nickname"] = nickname
	}
	if avatar != "" {
		updates["avatar"] = avatar
	}

	if err := db.Model(&user).Updates(updates).Error; err != nil {
		return nil, err
	}

	// 重新加载用户数据
	if err := db.Where("id = ?", userID).First(&user).Error; err != nil {
		return nil, err
	}

	return &user, nil
}

// UserDelete 删除用户
func UserDelete(userID string) error {
	db := model.GetDB()
	return db.Transaction(func(tx *gorm.DB) error {
		var user model.UserModel
		if err := tx.Where("id = ?", userID).First(&user).Error; err != nil {
			return ErrUserNotFound
		}

		if err := requireOtherActiveAdmin(tx, user); err != nil {
			return err
		}

		if err := revokeAllUserTokensTx(tx, userID); err != nil {
			return err
		}
		if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&model.OAuthBindingModel{}).Error; err != nil {
			return err
		}
		if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&model.OAuthConsentModel{}).Error; err != nil {
			return err
		}
		if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&model.PasswordResetTokenModel{}).Error; err != nil {
			return err
		}

		// Release unique username and email_key before soft-deleting so the name/email
		// can be re-created cleanly without colliding with the soft-deleted row.
		releasedUsername := user.Username + ".deleted." + user.ID
		if err := tx.Model(&user).Updates(map[string]any{
			"username":   releasedUsername,
			"email":      "",
			"email_key":  nil,
			"updated_at": time.Now(),
		}).Error; err != nil {
			return err
		}

		return tx.Delete(&user).Error
	})
}

// UserDisable 禁用/启用用户
func UserDisable(userID string, disabled bool) (*model.UserModel, error) {
	db := model.GetDB()
	var user model.UserModel
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ?", userID).First(&user).Error; err != nil {
			return ErrUserNotFound
		}

		if disabled {
			if err := requireOtherActiveAdmin(tx, user); err != nil {
				return err
			}
		}

		if err := tx.Model(&user).Updates(map[string]interface{}{
			"disabled":   disabled,
			"updated_at": time.Now(),
		}).Error; err != nil {
			return err
		}

		if disabled {
			if err := revokeAllUserTokensTx(tx, userID); err != nil {
				return err
			}
		}

		return tx.Where("id = ?", userID).First(&user).Error
	}); err != nil {
		return nil, err
	}

	return &user, nil
}

// UserSetAdmin 设置用户管理员权限
func UserSetAdmin(userID string, isAdmin bool) (*model.UserModel, error) {
	var user model.UserModel
	err := model.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ?", userID).First(&user).Error; err != nil {
			return ErrUserNotFound
		}
		if !isAdmin {
			if err := requireOtherActiveAdmin(tx, user); err != nil {
				return err
			}
		}
		return tx.Model(&user).Updates(map[string]any{"is_admin": isAdmin, "updated_at": time.Now()}).Error
	})
	if err != nil {
		return nil, err
	}
	user.IsAdmin = isAdmin
	return &user, nil
}

func requireOtherActiveAdmin(tx *gorm.DB, user model.UserModel) error {
	if !user.IsAdmin || user.Disabled {
		return nil
	}
	var count int64
	if err := tx.Model(&model.UserModel{}).Where("is_admin = ? AND disabled = ? AND id <> ?", true, false, user.ID).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return ErrLastAdmin
	}
	return nil
}

// UserListRequest 用户列表查询参数
type UserListRequest struct {
	Keyword         string
	IncludeDisabled bool
}

// UserList 获取用户列表
func UserList(req *UserListRequest, page, size int) ([]*model.UserModel, int64, error) {
	db := model.GetDB()

	if req == nil {
		req = &UserListRequest{}
	}

	query := db.Model(&model.UserModel{})

	if req.Keyword != "" {
		keyword := "%" + req.Keyword + "%"
		query = query.Where("username LIKE ? OR nickname LIKE ?", keyword, keyword)
	}

	if !req.IncludeDisabled {
		query = query.Where("disabled = ?", false)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * size
	var users []*model.UserModel
	if err := query.Order("created_at DESC").Offset(offset).Limit(size).Find(&users).Error; err != nil {
		return nil, 0, err
	}

	return users, total, nil
}

// UserBindEmail 绑定邮箱
func UserBindEmail(userID, email string) (*model.UserModel, error) {
	db := model.GetDB()

	email = NormalizeEmail(email)
	if email == "" {
		return nil, ErrInvalidCredentials
	}
	emailKey := email

	// 检查邮箱是否已被其他用户绑定
	var existing model.UserModel
	if err := db.Where("id != ? AND (email_key = ? OR LOWER(email) = ?)", userID, emailKey, emailKey).First(&existing).Error; err == nil {
		return nil, ErrEmailTaken
	}

	// 查找用户
	var user model.UserModel
	if err := db.Where("id = ?", userID).First(&user).Error; err != nil {
		return nil, ErrUserNotFound
	}

	// 更新邮箱
	if err := db.Model(&user).Updates(map[string]interface{}{
		"email":          email,
		"email_key":      emailKey,
		"email_verified": true,
		"updated_at":     time.Now(),
	}).Error; err != nil {
		if isUniqueConstraintError(err) {
			return nil, ErrEmailTaken
		}
		return nil, err
	}

	// 重新加载用户数据
	if err := db.Where("id = ?", userID).First(&user).Error; err != nil {
		return nil, err
	}

	return &user, nil
}

// UserGetByEmail 通过邮箱获取用户
func UserGetByEmail(email string) (*model.UserModel, error) {
	db := model.GetDB()
	email = NormalizeEmail(email)

	var user model.UserModel
	if err := db.Where("email_key = ? OR LOWER(email) = ?", email, email).First(&user).Error; err != nil {
		return nil, ErrUserNotFound
	}
	return &user, nil
}

func revokeAllUserTokensTx(db *gorm.DB, userID string) error {
	if err := db.Where("user_id = ?", userID).Delete(&model.AccessTokenModel{}).Error; err != nil {
		return err
	}

	if err := db.Where("user_id = ?", userID).Delete(&model.OAuthAccessTokenModel{}).Error; err != nil {
		return err
	}

	if err := db.Model(&model.OAuthRefreshTokenModel{}).Where("user_id = ?", userID).Update("revoked", true).Error; err != nil {
		return err
	}

	return nil
}

// isUniqueConstraintError 检查是否为唯一约束错误
func isUniqueConstraintError(err error) bool {
	return errors.Is(err, gorm.ErrDuplicatedKey)
}
