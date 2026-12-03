package gorm_max_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/Lookfukc/gorm-max"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// testUser 集成测试模型。
type testUser struct {
	ID    int64  `gorm:"primaryKey"`
	Name  string `gorm:"size:64"`
	Email string `gorm:"size:128;uniqueIndex"`
	Age   int
}

var dbSeq int

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dbSeq++
	dsn := fmt.Sprintf("file:gmdbs%d?mode=memory&cache=shared", dbSeq)
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&testUser{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func newSvc(t *testing.T) *gorm_max.Service[testUser] {
	t.Helper()
	return gorm_max.NewService[testUser](newDB(t))
}

func seed(ctx context.Context, t *testing.T, svc *gorm_max.Service[testUser]) {
	t.Helper()
	users := []*testUser{
		{Name: "tom", Email: "tom@x.com", Age: 11},
		{Name: "atom", Email: "atom@x.com", Age: 22},
		{Name: "jerry", Email: "jerry@x.com", Age: 33},
		{Name: "tommy", Email: "tommy@x.com", Age: 44},
	}
	if err := svc.InsertBatch(ctx, users); err != nil {
		t.Fatalf("seed: %v", err)
	}
}

var (
	fID    = func(u *testUser) any { return &u.ID }
	fName  = func(u *testUser) any { return &u.Name }
	fEmail = func(u *testUser) any { return &u.Email }
	fAge   = func(u *testUser) any { return &u.Age }
)

// ---- CRUD 基础 ----

func TestInsertAndSelectByID(t *testing.T) {
	ctx := context.Background()
	svc := newSvc(t)
	u := &testUser{Name: "a", Email: "a@x.com", Age: 1}
	if err := svc.Insert(ctx, u); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if u.ID == 0 {
		t.Fatal("自增主键未回填")
	}
	got, err := svc.SelectByID(ctx, u.ID)
	if err != nil || got.Name != "a" {
		t.Fatalf("select: %v %+v", err, got)
	}
	if _, err := svc.SelectByID(ctx, 9999); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("未找到应返回 ErrRecordNotFound: %v", err)
	}
}

func TestUpdateByIDSkipsZeroAndChecksPK(t *testing.T) {
	ctx := context.Background()
	svc := newSvc(t)
	seed(ctx, t, svc)

	// 零值字段 Age=0 应被跳过:age 保持 22
	u := &testUser{ID: 2, Name: "atom2", Age: 0}
	if n, err := svc.UpdateByID(ctx, u); err != nil || n != 1 {
		t.Fatalf("update: %v %d", err, n)
	}
	got, _ := svc.SelectByID(ctx, 2)
	if got.Name != "atom2" || got.Age != 22 {
		t.Fatalf("零值应跳过: %+v", got)
	}

	// 主键缺失
	if _, err := svc.UpdateByID(ctx, &testUser{Name: "x"}); !errors.Is(err, gorm_max.ErrPrimaryKeyMissing) {
		t.Fatalf("应报 ErrPrimaryKeyMissing: %v", err)
	}
}

func TestDeleteAndFullTableGuards(t *testing.T) {
	ctx := context.Background()
	svc := newSvc(t)
	seed(ctx, t, svc)

	if n, err := svc.DeleteByID(ctx, 1); err != nil || n != 1 {
		t.Fatalf("delete by id: %v %d", err, n)
	}

	// 无 WHERE 的全表删除默认拒绝
	if _, err := svc.Delete(ctx, nil); !errors.Is(err, gorm_max.ErrFullTableDelete) {
		t.Fatalf("应报 ErrFullTableDelete: %v", err)
	}
	// WithAllowFullTable 放开
	m := gorm_max.NewMapper[testUser](svc.DB(ctx), gorm_max.WithAllowFullTable())
	if n, err := m.Delete(ctx, nil); err != nil || n != 3 {
		t.Fatalf("allow full delete: %v %d", err, n)
	}
}

// ---- Wrapper 条件 ----

func TestWrapperConditions(t *testing.T) {
	ctx := context.Background()
	svc := newSvc(t)
	seed(ctx, t, svc)

	// Like
	users, err := svc.SelectList(ctx, svc.Query().Like(fName, "tom"))
	if err != nil || len(users) != 3 {
		t.Fatalf("like tom: %v %d", err, len(users))
	}

	// In
	users, err = svc.SelectList(ctx, svc.Query().In(fName, "tom", "jerry"))
	if err != nil || len(users) != 2 {
		t.Fatalf("in: %v %d", err, len(users))
	}

	// Between
	users, err = svc.SelectList(ctx, svc.Query().Between(fAge, 20, 40))
	if err != nil || len(users) != 2 {
		t.Fatalf("between: %v %d", err, len(users))
	}

	// Or: age=11 OR age=44
	users, err = svc.SelectList(ctx, svc.Query().Eq(fAge, 11).Or().Eq(fAge, 44))
	if err != nil || len(users) != 2 {
		t.Fatalf("or: %v %d", err, len(users))
	}

	// 嵌套取反:NOT (name LIKE 'tom%' AND age > 30) → tom/atom/jerry(tommy 被排除)
	users, err = svc.SelectList(ctx, svc.Query().
		NotSub(func(q *gorm_max.QueryWrapper[testUser]) *gorm_max.QueryWrapper[testUser] {
			return q.LikeRight(fName, "tom").Gt(fAge, 30)
		}))
	if err != nil {
		t.Fatalf("not sub: %v", err)
	}
	if len(users) != 3 {
		t.Fatalf("not sub: %d", len(users))
	}

	// OrderBy + Limit
	users, err = svc.SelectList(ctx, svc.Query().OrderByDesc(fAge).Limit(2))
	if err != nil || len(users) != 2 || users[0].Age != 44 {
		t.Fatalf("order+limit: %v %+v", err, users)
	}

	// SelectOne
	one, err := svc.SelectOne(ctx, svc.Query().Eq(fEmail, "tom@x.com"))
	if err != nil || one.Name != "tom" {
		t.Fatalf("select one: %v %+v", err, one)
	}

	// Count / Exists
	if n, err := svc.SelectCount(ctx, svc.Query().Gt(fAge, 20)); err != nil || n != 3 {
		t.Fatalf("count: %v %d", err, n)
	}
	if ok, err := svc.Exists(ctx, svc.Query().Eq(fEmail, "nope@x.com")); err != nil || ok {
		t.Fatalf("exists: %v %v", err, ok)
	}
}

// LikeLeft/LikeRight 语义对齐 MyBatis-Plus:likeLeft = %值(后缀),likeRight = 值%(前缀)。
func TestLikeLeftRightSemantics(t *testing.T) {
	ctx := context.Background()
	svc := newSvc(t)
	seed(ctx, t, svc)

	// LikeLeft("tom") → LIKE '%tom':以 tom 结尾 → tom 与 atom 命中,tommy 不命中
	users, err := svc.SelectList(ctx, svc.Query().LikeLeft(fName, "tom"))
	if err != nil || len(users) != 2 {
		t.Fatalf("like left: %v %d", err, len(users))
	}
	for _, u := range users {
		if u.Name != "tom" && u.Name != "atom" {
			t.Fatalf("like left 命中异常: %+v", u)
		}
	}

	// LikeRight("tom") → LIKE 'tom%':tom/tommy 命中
	users, err = svc.SelectList(ctx, svc.Query().LikeRight(fName, "tom"))
	if err != nil || len(users) != 2 {
		t.Fatalf("like right: %v %+v", err, users)
	}
}

// ---- Update wrapper ----

func TestUpdateWrapper(t *testing.T) {
	ctx := context.Background()
	svc := newSvc(t)
	seed(ctx, t, svc)

	// Set + 条件
	if n, err := svc.Update(ctx, svc.NewUpdate().Set(fName, "tom2").Eq(fID, 1)); err != nil || n != 1 {
		t.Fatalf("update: %v %d", err, n)
	}

	// Incr / Decr
	if n, err := svc.Update(ctx, svc.NewUpdate().Incr(fAge, 5).Eq(fID, 1)); err != nil || n != 1 {
		t.Fatalf("incr: %v %d", err, n)
	}
	got, _ := svc.SelectByID(ctx, 1)
	if got.Age != 16 {
		t.Fatalf("incr 后应为 16: %d", got.Age)
	}
	if _, err := svc.Update(ctx, svc.NewUpdate().Decr(fAge, 6).Eq(fID, 1)); err != nil {
		t.Fatalf("decr: %v", err)
	}
	got, _ = svc.SelectByID(ctx, 1)
	if got.Age != 10 {
		t.Fatalf("decr 后应为 10: %d", got.Age)
	}

	// SetExpr
	if _, err := svc.Update(ctx, svc.NewUpdate().SetExpr(fAge, "age + ?", 100).Eq(fID, 1)); err != nil {
		t.Fatalf("set expr: %v", err)
	}

	// 缺 SET
	if _, err := svc.Update(ctx, svc.NewUpdate().Eq(fID, 1)); !errors.Is(err, gorm_max.ErrNoSetClause) {
		t.Fatalf("应报 ErrNoSetClause: %v", err)
	}

	// 无 WHERE 全表更新拒绝
	if _, err := svc.Update(ctx, svc.NewUpdate().Set(fName, "x")); !errors.Is(err, gorm_max.ErrFullTableUpdate) {
		t.Fatalf("应报 ErrFullTableUpdate: %v", err)
	}

	// Update 路径不可翻译的子句显式报错(旧版静默丢弃);
	// 桥接方法返回 *UpdateWrapper,链式调用不断链
	uw := svc.NewUpdate().Set(fName, "y")
	uw.Joins("LEFT JOIN test_users t2 ON t2.id = test_users.id")
	if _, err := svc.Update(ctx, uw); !errors.Is(err, gorm_max.ErrUpdateClauseIgnored) {
		t.Fatalf("joins 应报 ErrUpdateClauseIgnored: %v", err)
	}
	if _, err := svc.Update(ctx, svc.NewUpdate().Set(fName, "y").Eq(fID, 1).Limit(5)); !errors.Is(err, gorm_max.ErrUpdateClauseIgnored) {
		t.Fatalf("limit 应报 ErrUpdateClauseIgnored: %v", err)
	}
}

// UpdateWrapper.Clone 深拷贝:克隆追加条件不影响原件的行为。
func TestUpdateWrapperClone(t *testing.T) {
	ctx := context.Background()
	svc := newSvc(t)
	seed(ctx, t, svc)

	base := svc.NewUpdate().Set(fName, "cloned").Eq(fID, 1)
	clone := base.Clone().Eq(fAge, 9999) // 克隆上追加永不命中的条件

	if n, err := svc.Update(ctx, clone); err != nil || n != 0 {
		t.Fatalf("克隆上的条件应生效(0 行): %v %d", err, n)
	}
	if n, err := svc.Update(ctx, base); err != nil || n != 1 {
		t.Fatalf("原件不受克隆影响(1 行): %v %d", err, n)
	}
	got, _ := svc.SelectByID(ctx, 1)
	if got.Name != "cloned" {
		t.Fatalf("更新应生效: %+v", got)
	}
}

// QueryWrapper.Clone:克隆追加条件不影响原件。
func TestQueryWrapperClone(t *testing.T) {
	ctx := context.Background()
	svc := newSvc(t)
	seed(ctx, t, svc)

	base := svc.Query().Like(fName, "tom")
	clone := base.Clone().Eq(fEmail, "tom@x.com")

	if n, err := svc.SelectCount(ctx, clone); err != nil || n != 1 {
		t.Fatalf("克隆条件应生效: %v %d", err, n)
	}
	if n, err := svc.SelectCount(ctx, base); err != nil || n != 3 {
		t.Fatalf("原件不受克隆影响: %v %d", err, n)
	}
}

// ---- 分页 ----

func TestSelectPage(t *testing.T) {
	ctx := context.Background()
	svc := newSvc(t)
	seed(ctx, t, svc)

	// 常规分页:第 2 页,每页 2 条,按 id 排序
	res, err := svc.SelectPage(ctx, svc.Query().OrderByAsc(fID), &gorm_max.Page{Current: 2, Size: 2})
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if res.Total != 4 || res.Pages != 2 || len(res.Records) != 2 || res.Records[0].ID != 3 {
		t.Fatalf("page res: %+v", res)
	}

	// Size<=0 兜底默认 10(不再出现 Limit(0) 的空页矛盾)
	res, err = svc.SelectPage(ctx, nil, &gorm_max.Page{Current: 1})
	if err != nil || res.Size != gorm_max.DefaultPageSize || len(res.Records) != 4 {
		t.Fatalf("default size: %v %+v", err, res)
	}

	// Current<1 与负数 Size 兜底,不进 SQL
	res, err = svc.SelectPage(ctx, nil, &gorm_max.Page{Current: -3, Size: -1})
	if err != nil || res.Current != 1 || res.Size != gorm_max.DefaultPageSize || len(res.Records) != 4 {
		t.Fatalf("negative page: %v %+v", err, res)
	}

	// nil Page
	res, err = svc.SelectPage(ctx, nil, nil)
	if err != nil || len(res.Records) != 4 {
		t.Fatalf("nil page: %v %+v", err, res)
	}
}

// ---- Upsert ----

func TestInsertOnConflict(t *testing.T) {
	ctx := context.Background()
	svc := newSvc(t)
	seed(ctx, t, svc)

	// DoNothing(零值):email 冲突忽略,RowsAffected 0
	n, err := svc.InsertOnConflict(ctx, &testUser{Name: "dup", Email: "tom@x.com"}, gorm_max.ConflictAction{})
	if err != nil || n != 0 {
		t.Fatalf("do nothing: %v %d", err, n)
	}
	if c, _ := svc.SelectCount(ctx, nil); c != 4 {
		t.Fatalf("行数不应增加: %d", c)
	}

	// UpdateFields:冲突时更新 name
	n, err = svc.InsertOnConflict(ctx, &testUser{Name: "tom3", Email: "tom@x.com"}, gorm_max.ConflictAction{
		UpdateFields: []any{fName},
	})
	if err != nil || n != 1 {
		t.Fatalf("update fields: %v %d", err, n)
	}
	got, _ := svc.SelectOne(ctx, svc.Query().Eq(fEmail, "tom@x.com"))
	if got.Name != "tom3" {
		t.Fatalf("冲突应更新 name: %+v", got)
	}
	if c, _ := svc.SelectCount(ctx, nil); c != 4 {
		t.Fatalf("冲突不应新增行: %d", c)
	}

	// 互斥配置
	if _, err := svc.InsertOnConflict(ctx, &testUser{}, gorm_max.ConflictAction{Ignore: true, UpdateAll: true}); !errors.Is(err, gorm_max.ErrConflictActionInvalid) {
		t.Fatalf("应报 ErrConflictActionInvalid: %v", err)
	}

	// 批量 upsert:1 新增 + 1 冲突更新 = 2 行受影响
	n, err = svc.InsertBatchOnConflict(ctx, []*testUser{
		{Name: "new1", Email: "n1@x.com"},
		{Name: "tom4", Email: "tom@x.com"},
	}, gorm_max.ConflictAction{UpdateFields: []any{fName}})
	if err != nil || n != 2 {
		t.Fatalf("batch upsert: %v %d", err, n)
	}
}

// ---- SaveOrUpdate ----

func TestSaveOrUpdate(t *testing.T) {
	ctx := context.Background()
	svc := newSvc(t)

	u := &testUser{Name: "s", Email: "s@x.com"}
	if err := svc.SaveOrUpdate(ctx, u); err != nil {
		t.Fatalf("save: %v", err)
	}
	u.Name = "s2"
	if err := svc.SaveOrUpdate(ctx, u); err != nil {
		t.Fatalf("update: %v", err)
	}
	if c, _ := svc.SelectCount(ctx, nil); c != 1 {
		t.Fatalf("应只有 1 行: %d", c)
	}
}

// ---- 事务 ----

func TestTransactionRollback(t *testing.T) {
	ctx := context.Background()
	svc := newSvc(t)
	seed(ctx, t, svc)

	err := svc.Transaction(ctx, func(tx *gorm_max.Service[testUser]) error {
		if _, err := tx.DeleteByID(ctx, 1); err != nil {
			return err
		}
		if c, err := tx.SelectCount(ctx, nil); err != nil || c != 3 {
			t.Fatalf("事务内应为 3 行: %v %d", err, c)
		}
		return errors.New("boom")
	})
	if err == nil {
		t.Fatal("应返回回调错误")
	}
	if c, _ := svc.SelectCount(ctx, nil); c != 4 {
		t.Fatalf("回滚后应仍为 4 行: %d", c)
	}
}

// ---- 类型化字段 API ----

func TestTypedFieldAPI(t *testing.T) {
	ctx := context.Background()
	svc := newSvc(t)
	seed(ctx, t, svc)

	var (
		qName = gorm_max.NewString("name")
		qAge  = gorm_max.NewInt("age")
		qID   = gorm_max.NewInt64("id")
	)

	// name LIKE %tom% AND (age > 30):Or 分组整体 AND 接入 → 仅 tommy(44)
	users, err := svc.SelectList(ctx, svc.Query().
		Where(qName.Like("tom"), gorm_max.Or(qAge.Gt(30))).
		Order(qID.Desc()))
	if err != nil || len(users) != 1 {
		t.Fatalf("typed where: %v %d", err, len(users))
	}
	if users[0].ID != 4 {
		t.Fatalf("order desc: %+v", users[0])
	}

	// SetItems 更新
	n, err := svc.Update(ctx, svc.NewUpdate().SetItems(qAge.SetTo(99)).Where(qID.Eq(1)))
	if err != nil || n != 1 {
		t.Fatalf("set items: %v %d", err, n)
	}
}
