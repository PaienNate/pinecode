package model

// UserModel 用户表
type UserModel struct {
	StringPKBaseModel
	Nickname string `gorm:"null" json:"nickname"`
	Avatar   string `json:"avatar"`

	Username string `gorm:"uniqueIndex;not null" json:"username"`
	Password string `gorm:"not null" json:"-"`
	Disabled bool   `gorm:"not null;default:false" json:"-"`
	IsAdmin  bool   `gorm:"column:is_admin;not null;default:false" json:"-"`

	Email         string            `gorm:"index" json:"email"`
	EmailKey      *string           `gorm:"column:email_key;uniqueIndex" json:"-"`
	EmailVerified bool              `gorm:"not null;default:false" json:"-"`
	AccessToken   *AccessTokenModel `gorm:"-" json:"-"`
}

func (*UserModel) TableName() string {
	return "auth_users"
}

func (u *UserModel) SaveAvatar() {
	db.Model(u).Update("avatar", u.Avatar)
}

func (u *UserModel) SaveInfo() {
	db.Model(u).Select("nickname").Updates(u)
}
