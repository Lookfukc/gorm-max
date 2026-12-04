# gorm-max

[![Go Version](https://img.shields.io/badge/Go-1.23+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Go Reference](https://pkg.go.dev/badge/github.com/Lookfukc/gorm-max.svg)](https://pkg.go.dev/github.com/Lookfukc/gorm-max)
[![CI](https://github.com/Lookfukc/gorm-max/actions/workflows/ci.yml/badge.svg)](https://github.com/Lookfukc/gorm-max/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

基于 [GORM](https://gorm.io) 的 MyBatis-Plus 风格增强库。无侵入地保留 GORM 原有的模型、方言、钩子与迁移能力，在其上提供泛型 CRUD、类型安全条件构造器、分页、事务、原子 Upsert、插件与代码生成器。

## 特性

- **无侵入增强**：直接复用现有 `*gorm.DB` 与模型定义，随时可通过 `DB(ctx)` 下沉至原生 GORM。
- **泛型 CRUD**：通过 `NewMapper[T](db)` 或 `NewService[T](db)` 即可获得完整的增删改查、批量操作、分页与事务能力。
- **双重类型安全**：提供闭包选择器（编译期校验字段存在）与代码生成类型化字段（编译期同时校验字段与值类型）；列名均经 schema 解析与方言转义，参数统一占位符绑定。
- **开箱即用**：内置无 `WHERE` 全表更新/删除拦截、数据库级原子 Upsert、乐观锁、多租户隔离与字段代码生成器 `gormmaxgen`。

## 安装

要求 Go 1.23+：

```bash
go get github.com/Lookfukc/gorm-max
```

按需搭配 GORM 数据库驱动使用（如 `gorm.io/driver/mysql`、`gorm.io/driver/postgres`、`github.com/glebarez/sqlite`）。

## 快速开始

```go
package main

import (
	"context"
	"fmt"
	"time"

	gorm_max "github.com/Lookfukc/gorm-max"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

type User struct {
	ID        int64          `gorm:"primaryKey"`
	Name      string         `gorm:"size:64;index"`
	Age       int
	Email     string         `gorm:"size:128;uniqueIndex"`
	CreatedAt time.Time
	UpdatedAt time.Time
	DeletedAt gorm.DeletedAt `gorm:"index"`
}

func main() {
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	if err != nil {
		panic(err)
	}
	_ = db.AutoMigrate(&User{})

	ctx := context.Background()
	svc := gorm_max.NewService[User](db)

	// 插入
	_ = svc.Insert(ctx, &User{Name: "tom", Age: 20, Email: "tom@example.com"})

	// 闭包式条件查询（编译期校验字段）
	users, _ := svc.SelectList(ctx, svc.Query().
		Like(func(u *User) any { return &u.Name }, "tom").
		Gt(func(u *User) any { return &u.Age }, 10).
		OrderByDesc(func(u *User) any { return &u.ID }))
	fmt.Println("users:", len(users))

	// 分页查询
	page, _ := svc.SelectPage(ctx,
		svc.Query().Gt(func(u *User) any { return &u.Age }, 0),
		&gorm_max.Page{Current: 1, Size: 10})
	fmt.Printf("total=%d pages=%d\n", page.Total, page.Pages)

	// 条件更新（支持写入零值与原子自增）
	_, _ = svc.Update(ctx, svc.NewUpdate().
		Incr(func(u *User) any { return &u.Age }, 1).
		Eq(func(u *User) any { return &u.Name }, "tom"))

	// 事务（返回 error 自动回滚，支持嵌套 SavePoint）
	_ = svc.Transaction(ctx, func(tx *gorm_max.Service[User]) error {
		return tx.Insert(ctx, &User{Name: "jerry", Age: 18, Email: "jerry@example.com"})
	})
}
```

## 进阶能力

### 类型化字段与代码生成

使用 `gormmaxgen` 为模型生成类型化字段集合后，字段名与值类型均在编译期校验，且无运行时反射解析开销：

```go
q := query.User

users, err := svc.SelectList(ctx, svc.Query().
	Where(q.Name.Like("tom"), q.Age.Gt(10)).
	Order(q.ID.Desc()))

_, err = svc.Update(ctx, svc.NewUpdate().
	SetItems(q.Age.Incr(1)).
	Where(q.ID.Eq(1)))
```

生成方式见 [代码生成器指南](docs/guides/codegen.md) 与 [`example/gen/main.go`](example/gen/main.go)。

### 原子 Upsert

```go
affected, err := svc.InsertOnConflict(ctx, user, gorm_max.ConflictAction{
	Columns:      []string{"email"},
	UpdateFields: []any{func(u *User) any { return &u.Name }},
})
```

### 插件（乐观锁与多租户）

```go
import "github.com/Lookfukc/gorm-max/plugin"

// 打开 *gorm.DB 后注册一次即可作用于所有会话
_ = plugin.RegisterOptimisticLock(db) // 模型字段标注 `gorm:"version"` 自动生效
_ = plugin.RegisterTenant(db, plugin.WithSkipTables("tenants"))

// 请求链路通过 ctx 注入租户标识
ctx = plugin.WithTenant(ctx, "tenant-a")
```

## 与 MyBatis-Plus 概念对照

| MyBatis-Plus | gorm-max |
|---|---|
| `BaseMapper<T>` / `IService<T>` | `NewMapper[T](db)` / `NewService[T](db)` |
| `QueryWrapper` / `LambdaQueryWrapper` | `QueryWrapper[T]` / [类型化字段](docs/guides/typed-field.md) |
| `UpdateWrapper` / `LambdaUpdateWrapper` | `UpdateWrapper[T]`（支持 `Set`、`SetExpr`、`Incr`、`Decr`、`SetItems`） |
| `selectPage` + 分页插件 | 内置 `SelectPage(ctx, w, &Page{...})` |
| `@TableLogic` | 模型定义 `gorm.DeletedAt` 字段 |
| `@Version` + 乐观锁插件 | `gorm:"version"` 标签 + `plugin.RegisterOptimisticLock` |
| `TenantLineInnerInterceptor` | `plugin.RegisterTenant` + `plugin.WithTenant` |
| 防止全表更新与删除插件 | 默认开启（可通过 `WithAllowFullTable()` 放开） |
| 代码生成器 | [`gormmaxgen`](docs/guides/codegen.md) |
| `@Transactional` | `Transaction(ctx, fn)`（支持嵌套 SavePoint） |

## 文档

新用户建议从 [快速开始](docs/getting-started.md) 阅读，现有项目集成请参考 [接入手册](docs/INTEGRATION.md)。

### 使用指南

- [CRUD 接口](docs/guides/crud.md) — Mapper/Service 全景、更新语义、软删与全表保护
- [条件构造器](docs/guides/wrapper.md) — 闭包与类型化两套写法、嵌套分组、投影/JOIN/行锁
- [类型化字段](docs/guides/typed-field.md) — 编译期值类型校验写法
- [分页](docs/guides/page.md) — `Page` 与 `PageResult`
- [事务](docs/guides/transaction.md) — 事务回调与手动事务绑定
- [原子 Upsert](docs/guides/upsert.md) — `ConflictAction` 策略与方言行为差异
- [插件](docs/guides/plugin.md) — 乐观锁与多租户隔离
- [代码生成器](docs/guides/codegen.md) — `gormmaxgen` 配置与类型映射规则

### API 参考

- [API 总索引](docs/API.md)
- [Mapper 与 Service](docs/api/mapper.md)
- [QueryWrapper](docs/api/query-wrapper.md) · [UpdateWrapper](docs/api/update-wrapper.md)
- [类型化字段](docs/api/typed-field.md) · [原子 Upsert](docs/api/upsert.md) · [插件](docs/api/plugin.md) · [代码生成](docs/api/codegen.md)

## 使用约定

- `QueryWrapper` 与 `UpdateWrapper` 实例非并发安全，每次请求新建，复用基础条件请调用 `Clone()`。
- `UpdateByID` 遵循 GORM 结构体更新语义并跳过零值字段；需要写入零值请使用 `Update` 搭配 `Set` 或 `SetItems`。
- `LikeLeft` 匹配 `%value`（后缀），`LikeRight` 匹配 `value%`（前缀），与 MyBatis-Plus 保持一致。
- 携带 `GroupBy` 或 `Distinct` 的构造器不建议直接传入 `SelectPage`。
- 乐观锁仅作用于结构体更新（版本为 0 视为未启用，发生冲突时自动还原实体版本号）。

## 项目结构

```text
gorm-max/
├── doc.go / mapper.go / service.go / wrapper.go / column.go / field.go / page.go / conflict.go
├── plugin/          # 乐观锁与多租户插件
├── gormmaxgen/      # 类型化字段代码生成器
├── example/         # 完整示例与生成产物
└── docs/            # 指南、API 参考与接入手册
```

## 开发与测试

测试基于纯 Go 内存 SQLite（无需 CGO），直接运行即可：

```bash
go test -race ./...
```

## License

本项目基于 [MIT License](LICENSE) 开源。
