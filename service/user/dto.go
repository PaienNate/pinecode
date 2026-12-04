package user

import (
	"time"

	"auth/model"
)

// UserDTO 用户数据传输对象
type UserDTO struct {
	Id            string     `json:"id"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	DeletedAt     *time.Time `json:"deletedAt,omitempty"`
	Nickname      string     `json:"nickname,omitempty"`
	Avatar        string     `json:"avatar,omitempty"`
	Username      string     `json:"username"`
	Email         string     `json:"email,omitempty"`
	EmailVerified bool       `json:"emailVerified"`
	Disabled      bool       `json:"disabled"`
	IsAdmin       bool       `json:"isAdmin"`
}

// ToUserDTO 将 UserModel 转换为 UserDTO
func ToUserDTO(user *model.UserModel) *UserDTO {
	if user == nil {
		return nil
	}

	var deletedAt *time.Time
	if user.DeletedAt.Valid {
		t := user.DeletedAt.Time
		deletedAt = &t
	}

	return &UserDTO{
		Id:            user.ID,
		CreatedAt:     user.CreatedAt,
		UpdatedAt:     user.UpdatedAt,
		DeletedAt:     deletedAt,
		Nickname:      user.Nickname,
		Avatar:        user.Avatar,
		Username:      user.Username,
		Email:         user.Email,
		EmailVerified: user.EmailVerified,
		Disabled:      user.Disabled,
		IsAdmin:       user.IsAdmin,
	}
}

// ToUserDTOs 批量转换用户列表
func ToUserDTOs(users []*model.UserModel) []*UserDTO {
	if len(users) == 0 {
		return []*UserDTO{}
	}
	result := make([]*UserDTO, len(users))
	for i, user := range users {
		result[i] = ToUserDTO(user)
	}
	return result
}
