package plugin

import (
	"context"
	"reflect"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

type tenantCtxKey struct{}

// WithTenant 将租户标识写入 ctx，配合 RegisterTenant 使用。
func WithTenant(ctx context.Context, tenant string) context.Context {
	return context.WithValue(ctx, tenantCtxKey{}, tenant)
}

func tenantFrom(ctx context.Context) (string, bool) {
	v, _ := ctx.Value(tenantCtxKey{}).(string)
	return v, v != ""
}

// TenantConfig 定义多租户插件配置。
type TenantConfig struct {
	Column     string   // 租户列名，默认 tenant_id
	SkipTables []string // 跳过租户隔离的表名列表
}

// TenantOption 用于配置多租户插件。
type TenantOption func(*TenantConfig)

// WithTenantColumn 指定租户列名，覆盖默认值 tenant_id。
func WithTenantColumn(col string) TenantOption {
	return func(c *TenantConfig) { c.Column = col }
}

// WithSkipTables 追加跳过租户隔离的表名。
func WithSkipTables(tables ...string) TenantOption {
	return func(c *TenantConfig) { c.SkipTables = append(c.SkipTables, tables...) }
}

// RegisterTenant 注册多租户隔离插件。
//
// 当 ctx 携带租户标识且模型包含租户列（默认 tenant_id）时：
//   - 查询、更新、删除自动追加 WHERE <column> = ?；
//   - 插入时若实体租户字段为零值则自动填充，显式赋值优先；
//   - ctx 未携带租户、模型无租户列或表在 SkipTables 中时自动跳过。
func RegisterTenant(db *gorm.DB, opts ...TenantOption) error {
	cfg := TenantConfig{Column: "tenant_id"}
	for _, o := range opts {
		o(&cfg)
	}
	cb := db.Callback()
	if err := cb.Create().Before("gorm:create").
		Register("gorm_max:tenant_create", tenantCreateCallback(cfg)); err != nil {
		return err
	}
	if err := cb.Query().Before("gorm:query").
		Register("gorm_max:tenant_query", tenantWhereCallback(cfg)); err != nil {
		return err
	}
	if err := cb.Update().Before("gorm:update").
		Register("gorm_max:tenant_update", tenantWhereCallback(cfg)); err != nil {
		return err
	}
	return cb.Delete().Before("gorm:delete").
		Register("gorm_max:tenant_delete", tenantWhereCallback(cfg))
}

func tenantCreateCallback(cfg TenantConfig) func(*gorm.DB) {
	return func(db *gorm.DB) {
		tenant, ok := tenantFrom(db.Statement.Context)
		if !ok || skipTable(db, cfg) {
			return
		}
		f := db.Statement.Schema.FieldsByDBName[cfg.Column]
		if f == nil {
			return
		}
		rv := reflect.Indirect(reflect.ValueOf(db.Statement.Dest))
		switch rv.Kind() {
		case reflect.Struct:
			fillTenant(db, f, rv, tenant)
		case reflect.Slice, reflect.Array:
			for i := 0; i < rv.Len(); i++ {
				fillTenant(db, f, rv.Index(i), tenant)
			}
		}
	}
}

func tenantWhereCallback(cfg TenantConfig) func(*gorm.DB) {
	return func(db *gorm.DB) {
		tenant, ok := tenantFrom(db.Statement.Context)
		if !ok || skipTable(db, cfg) {
			return
		}
		if _, has := db.Statement.Schema.FieldsByDBName[cfg.Column]; !has {
			return
		}
		db.Statement.AddClause(clause.Where{Exprs: []clause.Expression{
			clause.Eq{Column: clause.Column{Name: cfg.Column}, Value: tenant},
		}})
	}
}

func fillTenant(db *gorm.DB, f *schema.Field, v reflect.Value, tenant string) {
	v = reflect.Indirect(v)
	if v.Kind() != reflect.Struct || !v.CanAddr() {
		return
	}
	if _, zero := f.ValueOf(db.Statement.Context, v); !zero {
		return
	}
	if err := f.Set(db.Statement.Context, v, tenant); err != nil {
		db.AddError(err)
	}
}

func skipTable(db *gorm.DB, cfg TenantConfig) bool {
	return db.Statement == nil || db.Statement.Schema == nil ||
		slices.Contains(cfg.SkipTables, db.Statement.Schema.Table)
}
