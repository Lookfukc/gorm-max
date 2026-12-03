package plugin_test

import (
	"context"
	"testing"

	"github.com/Lookfukc/gorm-max"
	"github.com/Lookfukc/gorm-max/plugin"
)

// 版本冲突(0 行受影响)时,传入实体的 version 应回滚为旧值,
// 而不是把 +1 后的版本泄漏给调用方(重试时用错版本)。
func TestOptimisticLockRestoresVersionOnConflict(t *testing.T) {
	db := newPluginDB(t, &versionUser{})
	if err := plugin.RegisterOptimisticLock(db); err != nil {
		t.Fatalf("register: %v", err)
	}
	m := gorm_max.NewMapper[versionUser](db)
	ctx := context.Background()

	u := &versionUser{Name: "a", Version: 1}
	if err := m.Insert(ctx, u); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// 正常更新成功:实体 version 回填为 2
	u.Name = "a2"
	if n, err := m.UpdateByID(ctx, u); err != nil || n != 1 {
		t.Fatalf("update: %v %d", err, n)
	}

	// 旧版本冲突:0 行,DB 已是 2,用 Version=1 提交
	stale := &versionUser{ID: u.ID, Name: "a3", Version: 1}
	if n, err := m.UpdateByID(ctx, stale); err != nil || n != 0 {
		t.Fatalf("冲突应 0 行: %v %d", err, n)
	}
	if stale.Version != 1 {
		t.Fatalf("冲突后实体 version 应还原为 1,实际 %d(副作用外泄)", stale.Version)
	}

	// 用还原后的旧版本重试同样冲突;用新快照读到的 2 更新则成功
	fresh := &versionUser{ID: u.ID, Name: "a4", Version: 2}
	if n, err := m.UpdateByID(ctx, fresh); err != nil || n != 1 {
		t.Fatalf("新版本应更新成功: %v %d", err, n)
	}
}
