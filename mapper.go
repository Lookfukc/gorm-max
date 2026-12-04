package gorm_max

import (
	"context"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// 预定义错误。
var (
	ErrRecordNotFound      = gorm.ErrRecordNotFound
	ErrFullTableUpdate     = errors.New("gorm_max: 更新缺少 WHERE 条件(全表更新请用 WithAllowFullTable)")
	ErrFullTableDelete     = errors.New("gorm_max: 删除缺少 WHERE 条件(全表删除请用 WithAllowFullTable)")
	ErrPrimaryKeyMissing   = errors.New("gorm_max: 主键未设置")
	ErrNoSetClause         = errors.New("gorm_max: 缺少 SET 字段,请先调用 Set/SetExpr")
	ErrUpdateClauseIgnored = errors.New("gorm_max: Update 不支持 wrapper 上的 joins/applies/limit/offset/group/having/preload/lock/select 子句,请改用 Mapper.DB 手写该语句")
)

// MapperOption 用于配置 Mapper 实例。
type MapperOption func(*mapperConfig)

type mapperConfig struct {
	allowFullTable bool
	namer          schema.Namer
}

// WithAllowFullTable 允许执行无 WHERE 条件的全表更新与删除。
func WithAllowFullTable() MapperOption {
	return func(c *mapperConfig) { c.allowFullTable = true }
}

// WithNamer 指定表名与列名的命名策略；未指定时沿用 *gorm.DB 配置，默认 snake_case。
func WithNamer(n schema.Namer) MapperOption {
	return func(c *mapperConfig) { c.namer = n }
}

// Mapper 提供模型 T 的泛型 CRUD 能力，每次执行均基于独立 GORM 会话，可安全并发复用。
type Mapper[T any] struct {
	db  *gorm.DB
	res *resolver
	cfg mapperConfig
}

// NewMapper 创建绑定到指定 *gorm.DB 的泛型 Mapper。
func NewMapper[T any](db *gorm.DB, opts ...MapperOption) *Mapper[T] {
	var cfg mapperConfig
	for _, o := range opts {
		o(&cfg)
	}
	namer := cfg.namer
	if namer == nil {
		namer = db.Config.NamingStrategy
	}
	return &Mapper[T]{db: db, res: resolverOf[T](namer), cfg: cfg}
}

// NewQuery 创建继承当前 Mapper 命名策略的查询条件构造器。
func (m *Mapper[T]) NewQuery() *QueryWrapper[T] {
	return &QueryWrapper[T]{res: m.res}
}

// NewUpdate 创建继承当前 Mapper 命名策略的更新条件构造器。
func (m *Mapper[T]) NewUpdate() *UpdateWrapper[T] {
	return &UpdateWrapper[T]{QueryWrapper: QueryWrapper[T]{res: m.res}}
}

// Tx 返回绑定到事务 tx 的 Mapper 副本。
func (m *Mapper[T]) Tx(tx *gorm.DB) *Mapper[T] {
	clone := *m
	clone.db = tx
	return &clone
}

// Transaction 在事务中执行 fn，返回 error 或发生 panic 时自动回滚，支持嵌套事务（SavePoint）。
// 回调内应使用入参 tx 执行数据库操作。
func (m *Mapper[T]) Transaction(ctx context.Context, fn func(tx *Mapper[T]) error) error {
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(m.Tx(tx))
	})
}

func (m *Mapper[T]) session(ctx context.Context) *gorm.DB {
	return m.db.Session(&gorm.Session{NewDB: true}).WithContext(ctx).Model(new(T))
}

func (m *Mapper[T]) fullSession(ctx context.Context) *gorm.DB {
	return m.db.Session(&gorm.Session{NewDB: true, AllowGlobalUpdate: true}).WithContext(ctx).Model(new(T))
}

func (m *Mapper[T]) whereSQL(w *QueryWrapper[T]) (string, []any) {
	if w == nil {
		return "", nil
	}
	w.dialect = m.db.Dialector
	return w.buildSQL()
}

func (m *Mapper[T]) apply(s *gorm.DB, w *QueryWrapper[T]) *gorm.DB {
	if w == nil {
		return s
	}
	if sql, args := m.whereSQL(w); sql != "" {
		s = s.Where(sql, args...)
	}
	if g := w.buildGroupSQL(); g != "" {
		s = s.Group(g)
	}
	if h, hArgs := w.buildHavingSQL(); h != "" {
		s = s.Having(h, hArgs...)
	}
	for _, j := range w.joins {
		s = s.Joins(j.sql, j.args...)
	}
	if sel := w.buildSelectWithDistinct(); sel != "" {
		s = s.Select(sel)
	}
	for _, p := range w.preloads {
		s = s.Preload(p.assoc, p.args...)
	}
	for _, ord := range w.buildOrderSQL() {
		s = s.Order(ord)
	}
	if w.limit != nil {
		s = s.Limit(int(*w.limit))
	}
	if w.offset != nil {
		s = s.Offset(int(*w.offset))
	}
	for _, lk := range w.locking {
		s = s.Clauses(lk)
	}
	for _, fn := range w.applies {
		s = fn(s)
	}
	return s
}

// Insert 插入单条记录。
func (m *Mapper[T]) Insert(ctx context.Context, entity *T) error {
	return m.session(ctx).Create(entity).Error
}

// InsertBatch 批量插入记录，默认每批 500 条。
func (m *Mapper[T]) InsertBatch(ctx context.Context, entities []*T, batchSize ...int) error {
	if len(entities) == 0 {
		return nil
	}
	size := 500
	if len(batchSize) > 0 && batchSize[0] > 0 {
		size = batchSize[0]
	}
	return m.session(ctx).CreateInBatches(entities, size).Error
}

// UpdateByID 按实体主键更新非零值字段，主键为零值时返回 ErrPrimaryKeyMissing。
func (m *Mapper[T]) UpdateByID(ctx context.Context, entity *T) (int64, error) {
	if _, ok := m.res.pkValue(entity); !ok {
		return 0, ErrPrimaryKeyMissing
	}
	s := m.db.Session(&gorm.Session{NewDB: true}).WithContext(ctx).Updates(entity)
	return s.RowsAffected, s.Error
}

// Update 按 UpdateWrapper 构造的 SET 与 WHERE 子句更新记录，支持写入零值与表达式。
// 未设置 WHERE 条件且未启用 WithAllowFullTable 时返回 ErrFullTableUpdate。
func (m *Mapper[T]) Update(ctx context.Context, uw *UpdateWrapper[T]) (int64, error) {
	if err := uw.checkUpdateUsable(); err != nil {
		return 0, err
	}
	uw.dialect = m.db.Dialector
	sets := uw.setsMap()
	if len(sets) == 0 {
		return 0, ErrNoSetClause
	}
	sql, args := m.whereSQL(&uw.QueryWrapper)
	var s *gorm.DB
	if sql == "" {
		if !m.cfg.allowFullTable {
			return 0, ErrFullTableUpdate
		}
		s = m.fullSession(ctx)
	} else {
		s = m.session(ctx).Where(sql, args...)
	}
	s = s.Model(new(T)).Updates(sets)
	return s.RowsAffected, s.Error
}

// DeleteByID 按主键删除记录；模型包含软删字段时自动执行逻辑删除。
func (m *Mapper[T]) DeleteByID(ctx context.Context, id any) (int64, error) {
	s := m.session(ctx).Delete(new(T), id)
	return s.RowsAffected, s.Error
}

// Delete 按条件删除记录；未设置 WHERE 条件且未启用 WithAllowFullTable 时返回 ErrFullTableDelete。
func (m *Mapper[T]) Delete(ctx context.Context, w *QueryWrapper[T]) (int64, error) {
	sql, args := m.whereSQL(w)
	var s *gorm.DB
	if sql == "" {
		if !m.cfg.allowFullTable {
			return 0, ErrFullTableDelete
		}
		s = m.fullSession(ctx)
	} else {
		s = m.session(ctx).Where(sql, args...)
	}
	s = s.Delete(new(T))
	return s.RowsAffected, s.Error
}

// SelectByID 按主键查询单条记录，未找到时返回 ErrRecordNotFound。
func (m *Mapper[T]) SelectByID(ctx context.Context, id any) (*T, error) {
	var out T
	if err := m.session(ctx).First(&out, id).Error; err != nil {
		return nil, err
	}
	return &out, nil
}

// SelectOne 按条件查询单条记录（LIMIT 1），未找到时返回 ErrRecordNotFound。
func (m *Mapper[T]) SelectOne(ctx context.Context, w *QueryWrapper[T]) (*T, error) {
	var out T
	if err := m.apply(m.session(ctx), w).Limit(1).Take(&out).Error; err != nil {
		return nil, err
	}
	return &out, nil
}

// SelectList 按条件查询记录列表。
func (m *Mapper[T]) SelectList(ctx context.Context, w *QueryWrapper[T]) ([]*T, error) {
	var out []*T
	if err := m.apply(m.session(ctx), w).Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// SelectCount 统计满足条件的记录数。
func (m *Mapper[T]) SelectCount(ctx context.Context, w *QueryWrapper[T]) (int64, error) {
	var n int64
	err := m.apply(m.session(ctx), w).Count(&n).Error
	return n, err
}

// Exists 判断是否存在满足条件的记录。
func (m *Mapper[T]) Exists(ctx context.Context, w *QueryWrapper[T]) (bool, error) {
	n, err := m.SelectCount(ctx, w)
	return n > 0, err
}

// DB 返回绑定当前模型的独立 *gorm.DB 会话，用于执行原生 GORM 查询。
func (m *Mapper[T]) DB(ctx context.Context) *gorm.DB {
	return m.db.Session(&gorm.Session{NewDB: true}).WithContext(ctx).Model(new(T))
}

// SelectPage 执行分页查询，返回总数、页数与当前页记录。
func (m *Mapper[T]) SelectPage(ctx context.Context, w *QueryWrapper[T], p *Page) (*PageResult[T], error) {
	if p == nil {
		p = &Page{}
	}
	np := p.normalized()
	total, err := m.SelectCount(ctx, w)
	if err != nil {
		return nil, err
	}
	res := &PageResult[T]{Total: total, Current: np.Current, Size: np.Size}
	if total > 0 {
		res.Pages = (total + np.Size - 1) / np.Size
		var records []*T
		s := m.apply(m.session(ctx), w).Limit(int(np.Size)).Offset(int(np.offset()))
		if err := s.Find(&records).Error; err != nil {
			return nil, err
		}
		res.Records = records
	}
	return res, nil
}
