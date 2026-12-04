package gorm_max

import (
	"context"
	"errors"

	"gorm.io/gorm/clause"
)

// ConflictAction 定义唯一键冲突时的 Upsert 策略。
// 零值等价于 Ignore（忽略冲突行）；Ignore、UpdateAll 与 UpdateFields 至多指定其一。
type ConflictAction struct {
	// Columns 指定冲突判定列（仅 PostgreSQL/SQLite 生效，MySQL 按任意唯一键判定）。
	Columns []string
	// UpdateFields 指定冲突时更新的字段选择器列表。
	UpdateFields []any
	// UpdateAll 冲突时更新除主键与创建时间外的全部列。
	UpdateAll bool
	// Ignore 冲突时忽略本次写入。
	Ignore bool
}

// ErrConflictActionInvalid 表示 ConflictAction 同时配置了互斥策略。
var ErrConflictActionInvalid = errors.New("gorm_max: ConflictAction 配置冲突(Ignore/UpdateAll/UpdateFields 至多选一)")

func (m *Mapper[T]) buildOnConflict(act ConflictAction) (clause.OnConflict, error) {
	if (act.Ignore && (act.UpdateAll || len(act.UpdateFields) > 0)) ||
		(act.UpdateAll && len(act.UpdateFields) > 0) {
		return clause.OnConflict{}, ErrConflictActionInvalid
	}
	oc := clause.OnConflict{}
	for _, col := range act.Columns {
		oc.Columns = append(oc.Columns, clause.Column{Name: col})
	}
	switch {
	case act.UpdateAll:
		oc.UpdateAll = true
	case len(act.UpdateFields) > 0:
		cols := make([]string, 0, len(act.UpdateFields))
		for _, f := range act.UpdateFields {
			cols = append(cols, m.res.resolve(f).Name)
		}
		oc.DoUpdates = clause.AssignmentColumns(cols)
	default:
		oc.DoNothing = true
	}
	return oc, nil
}

// InsertOnConflict 执行数据库级原子 Upsert，返回受影响行数。
// MySQL 生成 ON DUPLICATE KEY UPDATE，PostgreSQL/SQLite 生成 ON CONFLICT 子句。
func (m *Mapper[T]) InsertOnConflict(ctx context.Context, entity *T, act ConflictAction) (int64, error) {
	oc, err := m.buildOnConflict(act)
	if err != nil {
		return 0, err
	}
	s := m.session(ctx).Clauses(oc).Create(entity)
	return s.RowsAffected, s.Error
}

// InsertBatchOnConflict 批量执行原子 Upsert，默认每批 500 条，返回受影响行数。
func (m *Mapper[T]) InsertBatchOnConflict(ctx context.Context, entities []*T, act ConflictAction, batchSize ...int) (int64, error) {
	if len(entities) == 0 {
		return 0, nil
	}
	oc, err := m.buildOnConflict(act)
	if err != nil {
		return 0, err
	}
	size := 500
	if len(batchSize) > 0 && batchSize[0] > 0 {
		size = batchSize[0]
	}
	s := m.session(ctx).Clauses(oc).CreateInBatches(entities, size)
	return s.RowsAffected, s.Error
}
