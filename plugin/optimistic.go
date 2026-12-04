// Package plugin 提供 GORM 扩展插件，包括乐观锁与多租户隔离。
//
// 在打开 *gorm.DB 后注册一次即可作用于所有会话：
//
//	db, _ := gorm.Open(...)
//	_ = plugin.RegisterOptimisticLock(db)
//	_ = plugin.RegisterTenant(db)
package plugin

import (
	"fmt"
	"reflect"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

// RegisterOptimisticLock 注册乐观锁插件。
//
// 模型中标注 gorm:"version" 的整型字段将自动参与乐观锁控制：以结构体为目标的更新
// 会自动附加 WHERE version = 旧值 并将版本号递增；若受影响行数为 0（发生版本冲突），
// 实体上的版本号会还原为旧值。版本号为 0 时视为未启用，map 更新不参与乐观锁。
func RegisterOptimisticLock(db *gorm.DB) error {
	if err := db.Callback().Update().Before("gorm:update").
		Register("gorm_max:optimistic_lock", optimisticLockCallback); err != nil {
		return err
	}
	return db.Callback().Update().After("gorm:update").
		Register("gorm_max:optimistic_lock_rollback", optimisticRollbackCallback)
}

type oldVersionKey struct{}

func optimisticLockCallback(db *gorm.DB) {
	stmt := db.Statement
	if stmt == nil || stmt.Schema == nil || stmt.Dest == nil {
		return
	}
	rv := reflect.Indirect(reflect.ValueOf(stmt.Dest))
	if rv.Kind() != reflect.Struct || !rv.CanAddr() {
		return
	}
	vf := findTaggedField(stmt.Schema, "VERSION")
	if vf == nil {
		return
	}
	old, zero := vf.ValueOf(stmt.Context, rv)
	if zero {
		return
	}
	oldV, err := toInt64(old)
	if err != nil {
		db.AddError(err)
		return
	}
	if err := vf.Set(stmt.Context, rv, oldV+1); err != nil {
		db.AddError(err)
		return
	}
	stmt.AddClause(clause.Where{Exprs: []clause.Expression{
		clause.Eq{Column: clause.Column{Name: vf.DBName}, Value: oldV},
	}})
	stmt.Settings.Store(oldVersionKey{}, oldV)
}

func optimisticRollbackCallback(db *gorm.DB) {
	stmt := db.Statement
	if stmt == nil || db.RowsAffected != 0 || stmt.Dest == nil {
		return
	}
	v, ok := stmt.Settings.Load(oldVersionKey{})
	if !ok {
		return
	}
	oldV, ok := v.(int64)
	if !ok {
		return
	}
	vf := findTaggedField(stmt.Schema, "VERSION")
	if vf == nil {
		return
	}
	rv := reflect.Indirect(reflect.ValueOf(stmt.Dest))
	if rv.Kind() != reflect.Struct || !rv.CanAddr() {
		return
	}
	_ = vf.Set(stmt.Context, rv, oldV)
}

func findTaggedField(s *schema.Schema, tagKey string) *schema.Field {
	for _, f := range s.Fields {
		if v, ok := f.TagSettings[tagKey]; ok && v != "" && v != "FALSE" {
			return f
		}
	}
	return nil
}

func toInt64(v any) (int64, error) {
	rv := reflect.Indirect(reflect.ValueOf(v))
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int64(rv.Uint()), nil
	}
	return 0, fmt.Errorf("gorm_max/plugin: 版本字段类型不支持: %T", v)
}
