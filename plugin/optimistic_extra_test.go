package plugin_test

import (
	"context"
	"testing"

	"github.com/Lookfukc/gorm-max"
	"github.com/Lookfukc/gorm-max/plugin"
)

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

	u.Name = "a2"
	if n, err := m.UpdateByID(ctx, u); err != nil || n != 1 {
		t.Fatalf("update: %v %d", err, n)
	}

	stale := &versionUser{ID: u.ID, Name: "a3", Version: 1}
	if n, err := m.UpdateByID(ctx, stale); err != nil || n != 0 {
		t.Fatalf("冲突应 0 行: %v %d", err, n)
	}
	if stale.Version != 1 {
		t.Fatalf("冲突后实体 version 应还原为 1,实际 %d(副作用外泄)", stale.Version)
	}

	fresh := &versionUser{ID: u.ID, Name: "a4", Version: 2}
	if n, err := m.UpdateByID(ctx, fresh); err != nil || n != 1 {
		t.Fatalf("新版本应更新成功: %v %d", err, n)
	}
}
