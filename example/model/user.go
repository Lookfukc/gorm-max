// Package model 定义示例数据模型。
package model

import (
	"time"

	"gorm.io/gorm"
)

// User 示例用户模型。
type User struct {
	ID        int64  `gorm:"primaryKey"`
	Name      string `gorm:"size:64;index"`
	Age       int
	Email     string
	CreatedAt time.Time
	UpdatedAt time.Time
	DeletedAt gorm.DeletedAt `gorm:"index"`
}
