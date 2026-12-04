package gorm_max

import (
	"context"

	"gorm.io/gorm"
)

// Service 内嵌 Mapper 并补充常用业务层组合方法（如 SaveOrUpdate、Query）。
type Service[T any] struct {
	*Mapper[T]
}

// NewService 创建绑定到指定 *gorm.DB 的泛型 Service。
func NewService[T any](db *gorm.DB, opts ...MapperOption) *Service[T] {
	return &Service[T]{Mapper: NewMapper[T](db, opts...)}
}

// Query 创建查询条件构造器，等价于 NewQuery。
func (s *Service[T]) Query() *QueryWrapper[T] { return s.NewQuery() }

// Transaction 在事务中执行 fn，语义同 Mapper.Transaction，回调入参为绑定该事务的 Service。
func (s *Service[T]) Transaction(ctx context.Context, fn func(tx *Service[T]) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(&Service[T]{Mapper: s.Tx(tx)})
	})
}

// SaveOrUpdate 根据主键是否为空自动选择插入或按主键更新。
func (s *Service[T]) SaveOrUpdate(ctx context.Context, entity *T) error {
	if _, ok := s.res.pkValue(entity); !ok {
		return s.Insert(ctx, entity)
	}
	_, err := s.UpdateByID(ctx, entity)
	return err
}

// SaveOrUpdateBatch 批量保存或更新：无主键记录聚合批量插入，有主键记录逐条按主键更新。
func (s *Service[T]) SaveOrUpdateBatch(ctx context.Context, entities []*T, batchSize ...int) error {
	var inserts []*T
	for _, e := range entities {
		if _, ok := s.res.pkValue(e); !ok {
			inserts = append(inserts, e)
			continue
		}
		if _, err := s.UpdateByID(ctx, e); err != nil {
			return err
		}
	}
	if len(inserts) > 0 {
		return s.InsertBatch(ctx, inserts, batchSize...)
	}
	return nil
}
