package gorm_max

import (
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Field 是字段选择器，以闭包形式引用模型字段。
// 推荐使用指针写法 return &u.Name，可按内存偏移直接定位；值写法 return u.Name 同样支持。
type Field[T any] func(*T) any

type logic uint8

const (
	logicAnd logic = iota
	logicOr
)

type cond[T any] struct {
	logic  logic
	sub    *QueryWrapper[T] // 非 nil 时为嵌套分组，忽略 op/col/vals
	negate bool             // 分组整体取反
	op     string           // 含占位符的 SQL 片段
	col    *Column
	vals   []any
}

func (c cond[T]) clone() cond[T] {
	c2 := c
	c2.vals = cloneSlice(c.vals)
	if c.sub != nil {
		c2.sub = c.sub.Clone()
	}
	return c2
}

func cloneSlice[S ~[]E, E any](s S) S {
	if s == nil {
		return nil
	}
	out := make(S, len(s))
	copy(out, s)
	return out
}

// QueryWrapper 是查询条件构造器，负责组装 WHERE、投影、排序、分组、JOIN 等子句。
// 实例非并发安全，不应跨 goroutine 复用；需要分叉时使用 Clone。
type QueryWrapper[T any] struct {
	res          *resolver
	dialect      gorm.Dialector // 由 Mapper 在执行前注入，用于列名转义
	conds        []cond[T]
	selects      []*Column
	orders       []order
	groups       []*Column
	havings      []havingClause
	preloads     []preloadClause
	joins        []joinClause
	distinct     bool
	distinctCols []*Column
	locking      []clause.Locking
	limit        *int64
	offset       *int64
	applies      []func(*gorm.DB) *gorm.DB
	pendingOr    bool
}

type order struct {
	col *Column
	dir string
}

type havingClause struct {
	sql  string
	args []any
}

type preloadClause struct {
	assoc string
	args  []any
}

type joinClause struct {
	sql  string
	args []any
}

// NewQuery 使用默认 snake_case 命名策略创建查询构造器。
// 通过 Mapper 或 Service 操作时，应改用它们的 NewQuery 方法以保持命名策略一致。
func NewQuery[T any]() *QueryWrapper[T] {
	return &QueryWrapper[T]{res: resolverOf[T](nil)}
}

// Eq 添加等于条件。
func (w *QueryWrapper[T]) Eq(f Field[T], v any) *QueryWrapper[T] { return w.add(" = ?", f, v) }

// Ne 添加不等于条件。
func (w *QueryWrapper[T]) Ne(f Field[T], v any) *QueryWrapper[T] { return w.add(" <> ?", f, v) }

// Gt 添加大于条件。
func (w *QueryWrapper[T]) Gt(f Field[T], v any) *QueryWrapper[T] { return w.add(" > ?", f, v) }

// Ge 添加大于等于条件。
func (w *QueryWrapper[T]) Ge(f Field[T], v any) *QueryWrapper[T] { return w.add(" >= ?", f, v) }

// Lt 添加小于条件。
func (w *QueryWrapper[T]) Lt(f Field[T], v any) *QueryWrapper[T] { return w.add(" < ?", f, v) }

// Le 添加小于等于条件。
func (w *QueryWrapper[T]) Le(f Field[T], v any) *QueryWrapper[T] { return w.add(" <= ?", f, v) }

// IsNull 添加 IS NULL 条件。
func (w *QueryWrapper[T]) IsNull(f Field[T]) *QueryWrapper[T] { return w.add(" IS NULL", f) }

// IsNotNull 添加 IS NOT NULL 条件。
func (w *QueryWrapper[T]) IsNotNull(f Field[T]) *QueryWrapper[T] { return w.add(" IS NOT NULL", f) }

// Like 添加包含匹配条件（LIKE '%kw%'）。
func (w *QueryWrapper[T]) Like(f Field[T], kw string) *QueryWrapper[T] {
	return w.add(" LIKE ?", f, "%"+kw+"%")
}

// NotLike 添加反向包含匹配条件（NOT LIKE '%kw%'）。
func (w *QueryWrapper[T]) NotLike(f Field[T], kw string) *QueryWrapper[T] {
	return w.add(" NOT LIKE ?", f, "%"+kw+"%")
}

// LikeLeft 添加后缀匹配条件（LIKE '%suffix'），通配符在左侧。
func (w *QueryWrapper[T]) LikeLeft(f Field[T], suffix string) *QueryWrapper[T] {
	return w.add(" LIKE ?", f, "%"+suffix)
}

// LikeRight 添加前缀匹配条件（LIKE 'prefix%'），通配符在右侧。
func (w *QueryWrapper[T]) LikeRight(f Field[T], prefix string) *QueryWrapper[T] {
	return w.add(" LIKE ?", f, prefix+"%")
}

// In 添加 IN 条件，vals 不能为空。
func (w *QueryWrapper[T]) In(f Field[T], vals ...any) *QueryWrapper[T] {
	return w.addIn(" IN ", f, vals)
}

// NotIn 添加 NOT IN 条件，vals 不能为空。
func (w *QueryWrapper[T]) NotIn(f Field[T], vals ...any) *QueryWrapper[T] {
	return w.addIn(" NOT IN ", f, vals)
}

func (w *QueryWrapper[T]) addIn(op string, f Field[T], vals []any) *QueryWrapper[T] {
	if len(vals) == 0 {
		panic("gorm_max: In/NotIn 需要至少一个值")
	}
	return w.add(op+placeholders(len(vals)), f, vals...)
}

// Between 添加区间条件（BETWEEN a AND b，闭区间）。
func (w *QueryWrapper[T]) Between(f Field[T], a, b any) *QueryWrapper[T] {
	return w.add(" BETWEEN ? AND ?", f, a, b)
}

// NotBetween 添加反向区间条件（NOT BETWEEN a AND b）。
func (w *QueryWrapper[T]) NotBetween(f Field[T], a, b any) *QueryWrapper[T] {
	return w.add(" NOT BETWEEN ? AND ?", f, a, b)
}

// Or 将下一个条件改为 OR 连接。
func (w *QueryWrapper[T]) Or() *QueryWrapper[T] {
	w.pendingOr = true
	return w
}

// AndSub 添加 AND 嵌套分组。
func (w *QueryWrapper[T]) AndSub(build func(*QueryWrapper[T]) *QueryWrapper[T]) *QueryWrapper[T] {
	return w.addSub(logicAnd, build)
}

// OrSub 添加 OR 嵌套分组。
func (w *QueryWrapper[T]) OrSub(build func(*QueryWrapper[T]) *QueryWrapper[T]) *QueryWrapper[T] {
	return w.addSub(logicOr, build)
}

// NotSub 添加取反的嵌套分组，组内条件以 AND 连接：NOT (a AND b)。
func (w *QueryWrapper[T]) NotSub(build func(*QueryWrapper[T]) *QueryWrapper[T]) *QueryWrapper[T] {
	sub := &QueryWrapper[T]{res: w.res, dialect: w.dialect}
	if build != nil {
		build(sub)
	}
	if len(sub.conds) == 0 {
		return w
	}
	w.conds = append(w.conds, cond[T]{logic: w.takeLogic(logicAnd), sub: sub, negate: true})
	return w
}

func (w *QueryWrapper[T]) addSub(l logic, build func(*QueryWrapper[T]) *QueryWrapper[T]) *QueryWrapper[T] {
	sub := &QueryWrapper[T]{res: w.res, dialect: w.dialect}
	if build != nil {
		build(sub)
	}
	if len(sub.conds) == 0 {
		return w
	}
	w.conds = append(w.conds, cond[T]{logic: w.takeLogic(l), sub: sub})
	return w
}

// Select 指定查询列；未调用时查询所有列。
func (w *QueryWrapper[T]) Select(fs ...Field[T]) *QueryWrapper[T] {
	for _, f := range fs {
		w.selects = append(w.selects, w.res.resolve(f))
	}
	return w
}

// OrderByAsc 添加升序排序。
func (w *QueryWrapper[T]) OrderByAsc(f Field[T]) *QueryWrapper[T] { return w.addOrder(f, "ASC") }

// OrderByDesc 添加降序排序。
func (w *QueryWrapper[T]) OrderByDesc(f Field[T]) *QueryWrapper[T] { return w.addOrder(f, "DESC") }

// GroupBy 添加分组列。带分组的构造器不应用于 SelectPage 或 SelectCount。
func (w *QueryWrapper[T]) GroupBy(fs ...Field[T]) *QueryWrapper[T] {
	for _, f := range fs {
		w.groups = append(w.groups, w.res.resolve(f))
	}
	return w
}

// Having 添加原生 HAVING 片段，参数使用占位符，例如 Having("COUNT(*) > ?", 1)。
func (w *QueryWrapper[T]) Having(sql string, args ...any) *QueryWrapper[T] {
	w.havings = append(w.havings, havingClause{sql: sql, args: args})
	return w
}

// Apply 注册对底层 *gorm.DB 的自定义处理函数，用于构造器未覆盖的场景。
func (w *QueryWrapper[T]) Apply(fn func(*gorm.DB) *gorm.DB) *QueryWrapper[T] {
	w.applies = append(w.applies, fn)
	return w
}

// Joins 添加原生 JOIN 子句，参数使用占位符；传入关联字段名时行为与 GORM 的关联 Join 一致。
func (w *QueryWrapper[T]) Joins(joinSQL string, args ...any) *QueryWrapper[T] {
	if joinSQL == "" {
		panic("gorm_max: Joins 片段不能为空")
	}
	w.joins = append(w.joins, joinClause{sql: joinSQL, args: args})
	return w
}

// Distinct 启用去重；传入字段时仅对指定列去重，未传字段时对所有列去重。
// 启用去重的构造器不应用于 SelectPage 或 SelectCount。
func (w *QueryWrapper[T]) Distinct(fs ...Field[T]) *QueryWrapper[T] {
	w.distinct = true
	for _, f := range fs {
		w.distinctCols = append(w.distinctCols, w.res.resolve(f))
	}
	return w
}

// Preload 添加关联预载，assoc 为模型的关联字段名，args 为预载条件。
func (w *QueryWrapper[T]) Preload(assoc string, args ...any) *QueryWrapper[T] {
	if assoc == "" {
		panic("gorm_max: Preload 关联名不能为空")
	}
	w.preloads = append(w.preloads, preloadClause{assoc: assoc, args: args})
	return w
}

// Limit 限制返回行数，n 不能为负数；与 SelectPage 同用时以分页参数为准。
func (w *QueryWrapper[T]) Limit(n int64) *QueryWrapper[T] {
	if n < 0 {
		panic("gorm_max: Limit 不能为负数")
	}
	w.limit = &n
	return w
}

// Offset 设置跳过的行数，n 不能为负数。
func (w *QueryWrapper[T]) Offset(n int64) *QueryWrapper[T] {
	if n < 0 {
		panic("gorm_max: Offset 不能为负数")
	}
	w.offset = &n
	return w
}

// LockOption 表示行锁的修饰选项。
type LockOption string

const (
	// LockNoWait 表示锁冲突时立即返回错误而不等待。
	LockNoWait LockOption = "NOWAIT"
	// LockSkipLocked 表示跳过已被其他事务锁定的行。
	LockSkipLocked LockOption = "SKIP LOCKED"
)

// ForUpdate 添加行级排他锁（FOR UPDATE），需在事务内使用。
func (w *QueryWrapper[T]) ForUpdate(opts ...LockOption) *QueryWrapper[T] {
	return w.addLock(clause.LockingStrengthUpdate, opts)
}

// ForShare 添加行级共享锁（FOR SHARE），需在事务内使用。
func (w *QueryWrapper[T]) ForShare(opts ...LockOption) *QueryWrapper[T] {
	return w.addLock(clause.LockingStrengthShare, opts)
}

func (w *QueryWrapper[T]) addLock(strength string, opts []LockOption) *QueryWrapper[T] {
	lk := clause.Locking{Strength: strength}
	for _, o := range opts {
		if lk.Options != "" {
			lk.Options += " "
		}
		lk.Options += string(o)
	}
	w.locking = append(w.locking, lk)
	return w
}

func (w *QueryWrapper[T]) add(op string, f Field[T], vals ...any) *QueryWrapper[T] {
	w.conds = append(w.conds, cond[T]{logic: w.takeLogic(logicAnd), op: op, col: w.res.resolve(f), vals: vals})
	return w
}

func (w *QueryWrapper[T]) takeLogic(def logic) logic {
	if w.pendingOr {
		w.pendingOr = false
		return logicOr
	}
	return def
}

func (w *QueryWrapper[T]) addOrder(f Field[T], dir string) *QueryWrapper[T] {
	w.orders = append(w.orders, order{col: w.res.resolve(f), dir: dir})
	return w
}

func (w *QueryWrapper[T]) buildSQL() (string, []any) {
	if len(w.conds) == 0 {
		return "", nil
	}
	var sb strings.Builder
	var args []any
	w.writeConds(&sb, &args, w.conds)
	return sb.String(), args
}

func (w *QueryWrapper[T]) writeConds(sb *strings.Builder, args *[]any, conds []cond[T]) {
	for i, c := range conds {
		if i > 0 {
			if c.logic == logicOr {
				sb.WriteString(" OR ")
			} else {
				sb.WriteString(" AND ")
			}
		}
		if c.sub != nil {
			if c.negate {
				sb.WriteString("NOT ")
			}
			sb.WriteString("(")
			w.writeConds(sb, args, c.sub.conds)
			sb.WriteString(")")
			continue
		}
		w.writeCol(sb, w.colName(c.col))
		sb.WriteString(c.op)
		*args = append(*args, c.vals...)
	}
}

// colName 在存在 JOIN 时为列名添加表名前缀，避免多表同名列歧义。
func (w *QueryWrapper[T]) colName(c *Column) string {
	if len(w.joins) > 0 && w.res.table != "" {
		return w.res.table + "." + c.Name
	}
	return c.Name
}

func (w *QueryWrapper[T]) writeCol(sb *strings.Builder, name string) {
	if w.dialect != nil {
		w.dialect.QuoteTo(sb, name)
	} else {
		sb.WriteString(name)
	}
}

func (w *QueryWrapper[T]) buildSelectSQL() string {
	if len(w.selects) == 0 {
		return ""
	}
	var sb strings.Builder
	for i, c := range w.selects {
		if i > 0 {
			sb.WriteString(", ")
		}
		w.writeCol(&sb, w.colName(c))
	}
	return sb.String()
}

func (w *QueryWrapper[T]) buildSelectWithDistinct() string {
	sel := w.buildSelectSQL()
	if !w.distinct {
		return sel
	}
	var sb strings.Builder
	sb.WriteString("DISTINCT ")
	if len(w.distinctCols) > 0 {
		for i, c := range w.distinctCols {
			if i > 0 {
				sb.WriteString(", ")
			}
			w.writeCol(&sb, w.colName(c))
		}
	} else if sel != "" {
		sb.WriteString(sel)
	} else {
		sb.WriteString("*")
	}
	return sb.String()
}

func (w *QueryWrapper[T]) buildGroupSQL() string {
	if len(w.groups) == 0 {
		return ""
	}
	var sb strings.Builder
	for i, c := range w.groups {
		if i > 0 {
			sb.WriteString(", ")
		}
		w.writeCol(&sb, w.colName(c))
	}
	return sb.String()
}

func (w *QueryWrapper[T]) buildHavingSQL() (string, []any) {
	if len(w.havings) == 0 {
		return "", nil
	}
	var sb strings.Builder
	var args []any
	for i, h := range w.havings {
		if i > 0 {
			sb.WriteString(" AND ")
		}
		sb.WriteString("(")
		sb.WriteString(h.sql)
		sb.WriteString(")")
		args = append(args, h.args...)
	}
	return sb.String(), args
}

func (w *QueryWrapper[T]) buildOrderSQL() []string {
	if len(w.orders) == 0 {
		return nil
	}
	out := make([]string, 0, len(w.orders))
	for _, o := range w.orders {
		var sb strings.Builder
		w.writeCol(&sb, w.colName(o.col))
		sb.WriteString(" ")
		sb.WriteString(o.dir)
		out = append(out, sb.String())
	}
	return out
}

// Clone 返回构造器的深拷贝，包含全部条件与嵌套分组，可用于复用基础条件。
func (w *QueryWrapper[T]) Clone() *QueryWrapper[T] {
	clone := &QueryWrapper[T]{
		res:          w.res,
		dialect:      w.dialect,
		distinct:     w.distinct,
		distinctCols: cloneSlice(w.distinctCols),
		selects:      cloneSlice(w.selects),
		orders:       cloneSlice(w.orders),
		groups:       cloneSlice(w.groups),
		havings:      cloneSlice(w.havings),
		preloads:     cloneSlice(w.preloads),
		joins:        cloneSlice(w.joins),
		locking:      cloneSlice(w.locking),
		applies:      cloneSlice(w.applies),
		pendingOr:    w.pendingOr,
	}
	if len(w.conds) > 0 {
		clone.conds = make([]cond[T], len(w.conds))
		for i, c := range w.conds {
			clone.conds[i] = c.clone()
		}
	}
	return clone
}

// Where 挂载类型化条件节点，多个条件默认以 AND 连接，分组通过 And、Or、Not 组合。
func (w *QueryWrapper[T]) Where(conds ...Cond) *QueryWrapper[T] {
	for i, c := range conds {
		ic := condFrom[T](c)
		if i == 0 && w.pendingOr {
			ic.logic = logicOr
			w.pendingOr = false
		}
		w.conds = append(w.conds, ic)
	}
	return w
}

// Order 挂载类型化排序项，例如 Order(q.ID.Desc(), q.Name.Asc())。
func (w *QueryWrapper[T]) Order(ords ...Order) *QueryWrapper[T] {
	for _, o := range ords {
		dir := "ASC"
		if o.desc {
			dir = "DESC"
		}
		w.orders = append(w.orders, order{col: &Column{Name: o.col}, dir: dir})
	}
	return w
}

// SelectF 按类型化字段句柄指定查询列。
func (w *QueryWrapper[T]) SelectF(fs ...FieldRef) *QueryWrapper[T] {
	for _, f := range fs {
		w.selects = append(w.selects, &Column{Name: f.Column()})
	}
	return w
}

// condFrom 将公开条件节点递归转换为内部渲染结构。
func condFrom[T any](c Cond) cond[T] {
	if len(c.sub) > 0 {
		sub := &QueryWrapper[T]{}
		for i, sc := range c.sub {
			ic := condFrom[T](sc)
			if i > 0 && c.join == logicOr {
				ic.logic = logicOr
			}
			sub.conds = append(sub.conds, ic)
		}
		return cond[T]{sub: sub, negate: c.negate}
	}
	return cond[T]{op: c.op, col: &Column{Name: c.col}, vals: c.vals}
}

type setClause struct {
	col  string
	val  any
	expr string
	args []any
	incr *incrAction
}

// incrAction 表示自增或自减动作。
type incrAction struct {
	neg bool
	n   int64
}

// UpdateWrapper 是更新构造器，在 QueryWrapper 的条件能力之上增加 SET 子句的构造。
// 实例非并发安全，不应跨 goroutine 复用；需要分叉时使用 Clone。
type UpdateWrapper[T any] struct {
	QueryWrapper[T]
	sets []setClause
}

// NewUpdate 使用默认 snake_case 命名策略创建更新构造器。
// 通过 Mapper 或 Service 操作时，应改用它们的 NewUpdate 方法以保持命名策略一致。
func NewUpdate[T any]() *UpdateWrapper[T] {
	return &UpdateWrapper[T]{QueryWrapper: *NewQuery[T]()}
}

// Set 设置字段值为 v。
func (w *UpdateWrapper[T]) Set(f Field[T], v any) *UpdateWrapper[T] {
	c := w.res.resolve(f)
	w.sets = append(w.sets, setClause{col: c.Name, val: v})
	return w
}

// SetExpr 将字段设置为表达式，例如 SetExpr(fAge, "age + ?", 1)。
func (w *UpdateWrapper[T]) SetExpr(f Field[T], expr string, args ...any) *UpdateWrapper[T] {
	c := w.res.resolve(f)
	w.sets = append(w.sets, setClause{col: c.Name, expr: expr, args: args})
	return w
}

// Incr 将整型字段自增 n，n 必须为正数。
func (w *UpdateWrapper[T]) Incr(f Field[T], n int64) *UpdateWrapper[T] {
	if n <= 0 {
		panic("gorm_max: Incr 的 n 必须为正数(自减请用 Decr)")
	}
	c := w.res.resolve(f)
	w.sets = append(w.sets, setClause{col: c.Name, incr: &incrAction{n: n}})
	return w
}

// Decr 将整型字段自减 n，n 必须为正数。
func (w *UpdateWrapper[T]) Decr(f Field[T], n int64) *UpdateWrapper[T] {
	if n <= 0 {
		panic("gorm_max: Decr 的 n 必须为正数(自增请用 Incr)")
	}
	c := w.res.resolve(f)
	w.sets = append(w.sets, setClause{col: c.Name, incr: &incrAction{neg: true, n: n}})
	return w
}

func (w *UpdateWrapper[T]) setsMap() map[string]any {
	if len(w.sets) == 0 {
		return nil
	}
	m := make(map[string]any, len(w.sets))
	for _, s := range w.sets {
		switch {
		case s.incr != nil:
			op := " + "
			if s.incr.neg {
				op = " - "
			}
			var sb strings.Builder
			w.writeCol(&sb, s.col)
			sb.WriteString(op)
			sb.WriteString("?")
			m[s.col] = gorm.Expr(sb.String(), s.incr.n)
		case s.expr != "":
			m[s.col] = gorm.Expr(s.expr, s.args...)
		default:
			m[s.col] = s.val
		}
	}
	return m
}

// checkUpdateUsable 校验构造器未携带无法翻译到 UPDATE 语句的子句。
func (w *UpdateWrapper[T]) checkUpdateUsable() error {
	switch {
	case len(w.joins) > 0, len(w.applies) > 0, w.limit != nil, w.offset != nil,
		len(w.groups) > 0, len(w.havings) > 0, len(w.preloads) > 0,
		len(w.locking) > 0, len(w.selects) > 0, w.distinct:
		return ErrUpdateClauseIgnored
	}
	return nil
}

// 以下方法桥接自内嵌的 QueryWrapper，以保证链式调用始终返回 *UpdateWrapper[T]。
// 其中仅条件类方法（比较、模糊、集合、范围、分组、Or、Where）会参与 UPDATE 语句；
// 其余子句无法翻译到 UPDATE，调用 Mapper.Update 时将返回 ErrUpdateClauseIgnored。

// Eq 添加等于条件。
func (w *UpdateWrapper[T]) Eq(f Field[T], v any) *UpdateWrapper[T] {
	w.QueryWrapper.Eq(f, v)
	return w
}

// Ne 添加不等于条件。
func (w *UpdateWrapper[T]) Ne(f Field[T], v any) *UpdateWrapper[T] {
	w.QueryWrapper.Ne(f, v)
	return w
}

// Gt 添加大于条件。
func (w *UpdateWrapper[T]) Gt(f Field[T], v any) *UpdateWrapper[T] {
	w.QueryWrapper.Gt(f, v)
	return w
}

// Ge 添加大于等于条件。
func (w *UpdateWrapper[T]) Ge(f Field[T], v any) *UpdateWrapper[T] {
	w.QueryWrapper.Ge(f, v)
	return w
}

// Lt 添加小于条件。
func (w *UpdateWrapper[T]) Lt(f Field[T], v any) *UpdateWrapper[T] {
	w.QueryWrapper.Lt(f, v)
	return w
}

// Le 添加小于等于条件。
func (w *UpdateWrapper[T]) Le(f Field[T], v any) *UpdateWrapper[T] {
	w.QueryWrapper.Le(f, v)
	return w
}

// Like 添加包含匹配条件（LIKE '%kw%'）。
func (w *UpdateWrapper[T]) Like(f Field[T], kw string) *UpdateWrapper[T] {
	w.QueryWrapper.Like(f, kw)
	return w
}

// NotLike 添加反向包含匹配条件（NOT LIKE '%kw%'）。
func (w *UpdateWrapper[T]) NotLike(f Field[T], kw string) *UpdateWrapper[T] {
	w.QueryWrapper.NotLike(f, kw)
	return w
}

// In 添加 IN 条件，vals 不能为空。
func (w *UpdateWrapper[T]) In(f Field[T], vals ...any) *UpdateWrapper[T] {
	w.QueryWrapper.In(f, vals...)
	return w
}

// NotIn 添加 NOT IN 条件，vals 不能为空。
func (w *UpdateWrapper[T]) NotIn(f Field[T], vals ...any) *UpdateWrapper[T] {
	w.QueryWrapper.NotIn(f, vals...)
	return w
}

// Between 添加区间条件（BETWEEN a AND b，闭区间）。
func (w *UpdateWrapper[T]) Between(f Field[T], a, b any) *UpdateWrapper[T] {
	w.QueryWrapper.Between(f, a, b)
	return w
}

// NotBetween 添加反向区间条件（NOT BETWEEN a AND b）。
func (w *UpdateWrapper[T]) NotBetween(f Field[T], a, b any) *UpdateWrapper[T] {
	w.QueryWrapper.NotBetween(f, a, b)
	return w
}

// IsNull 添加 IS NULL 条件。
func (w *UpdateWrapper[T]) IsNull(f Field[T]) *UpdateWrapper[T] {
	w.QueryWrapper.IsNull(f)
	return w
}

// IsNotNull 添加 IS NOT NULL 条件。
func (w *UpdateWrapper[T]) IsNotNull(f Field[T]) *UpdateWrapper[T] {
	w.QueryWrapper.IsNotNull(f)
	return w
}

// Or 将下一个条件改为 OR 连接。
func (w *UpdateWrapper[T]) Or() *UpdateWrapper[T] {
	w.QueryWrapper.Or()
	return w
}

// LikeLeft 添加后缀匹配条件（LIKE '%suffix'）。
func (w *UpdateWrapper[T]) LikeLeft(f Field[T], suffix string) *UpdateWrapper[T] {
	w.QueryWrapper.LikeLeft(f, suffix)
	return w
}

// LikeRight 添加前缀匹配条件（LIKE 'prefix%'）。
func (w *UpdateWrapper[T]) LikeRight(f Field[T], prefix string) *UpdateWrapper[T] {
	w.QueryWrapper.LikeRight(f, prefix)
	return w
}

// AndSub 添加 AND 嵌套分组。
func (w *UpdateWrapper[T]) AndSub(build func(*QueryWrapper[T]) *QueryWrapper[T]) *UpdateWrapper[T] {
	w.QueryWrapper.AndSub(build)
	return w
}

// OrSub 添加 OR 嵌套分组。
func (w *UpdateWrapper[T]) OrSub(build func(*QueryWrapper[T]) *QueryWrapper[T]) *UpdateWrapper[T] {
	w.QueryWrapper.OrSub(build)
	return w
}

// NotSub 添加取反的嵌套分组，组内条件以 AND 连接：NOT (a AND b)。
func (w *UpdateWrapper[T]) NotSub(build func(*QueryWrapper[T]) *QueryWrapper[T]) *UpdateWrapper[T] {
	w.QueryWrapper.NotSub(build)
	return w
}

// Where 挂载类型化条件节点，语义同 QueryWrapper.Where。
func (w *UpdateWrapper[T]) Where(conds ...Cond) *UpdateWrapper[T] {
	w.QueryWrapper.Where(conds...)
	return w
}

// SetItems 挂载类型化赋值项，可与 Set、SetExpr、Incr、Decr 混用。
func (w *UpdateWrapper[T]) SetItems(items ...SetItem) *UpdateWrapper[T] {
	for _, it := range items {
		w.sets = append(w.sets, setClause{col: it.col, val: it.val, incr: it.incr})
	}
	return w
}

// Clone 返回更新构造器的深拷贝，包含 SET 与全部条件。
func (w *UpdateWrapper[T]) Clone() *UpdateWrapper[T] {
	clone := &UpdateWrapper[T]{QueryWrapper: *w.QueryWrapper.Clone()}
	if len(w.sets) > 0 {
		clone.sets = make([]setClause, len(w.sets))
		for i, s := range w.sets {
			s2 := s
			s2.args = cloneSlice(s.args)
			if s.incr != nil {
				inc := *s.incr
				s2.incr = &inc
			}
			clone.sets[i] = s2
		}
	}
	return clone
}

// Select 指定查询列。该子句无法用于 Update，调用时返回 ErrUpdateClauseIgnored。
func (w *UpdateWrapper[T]) Select(fs ...Field[T]) *UpdateWrapper[T] {
	w.QueryWrapper.Select(fs...)
	return w
}

// SelectF 按类型化字段句柄指定查询列。该子句无法用于 Update，调用时返回 ErrUpdateClauseIgnored。
func (w *UpdateWrapper[T]) SelectF(fs ...FieldRef) *UpdateWrapper[T] {
	w.QueryWrapper.SelectF(fs...)
	return w
}

// OrderByAsc 添加升序排序（不参与 Update 执行）。
func (w *UpdateWrapper[T]) OrderByAsc(f Field[T]) *UpdateWrapper[T] {
	w.QueryWrapper.OrderByAsc(f)
	return w
}

// OrderByDesc 添加降序排序（不参与 Update 执行）。
func (w *UpdateWrapper[T]) OrderByDesc(f Field[T]) *UpdateWrapper[T] {
	w.QueryWrapper.OrderByDesc(f)
	return w
}

// Order 挂载类型化排序项（不参与 Update 执行）。
func (w *UpdateWrapper[T]) Order(ords ...Order) *UpdateWrapper[T] {
	w.QueryWrapper.Order(ords...)
	return w
}

// GroupBy 添加分组列。该子句无法用于 Update，调用时返回 ErrUpdateClauseIgnored。
func (w *UpdateWrapper[T]) GroupBy(fs ...Field[T]) *UpdateWrapper[T] {
	w.QueryWrapper.GroupBy(fs...)
	return w
}

// Having 添加原生 HAVING 片段。该子句无法用于 Update，调用时返回 ErrUpdateClauseIgnored。
func (w *UpdateWrapper[T]) Having(sql string, args ...any) *UpdateWrapper[T] {
	w.QueryWrapper.Having(sql, args...)
	return w
}

// Joins 添加原生 JOIN 子句。该子句无法用于 Update，调用时返回 ErrUpdateClauseIgnored。
func (w *UpdateWrapper[T]) Joins(joinSQL string, args ...any) *UpdateWrapper[T] {
	w.QueryWrapper.Joins(joinSQL, args...)
	return w
}

// Preload 添加关联预载。该子句无法用于 Update，调用时返回 ErrUpdateClauseIgnored。
func (w *UpdateWrapper[T]) Preload(assoc string, args ...any) *UpdateWrapper[T] {
	w.QueryWrapper.Preload(assoc, args...)
	return w
}

// Distinct 启用去重。该子句无法用于 Update，调用时返回 ErrUpdateClauseIgnored。
func (w *UpdateWrapper[T]) Distinct(fs ...Field[T]) *UpdateWrapper[T] {
	w.QueryWrapper.Distinct(fs...)
	return w
}

// Limit 限制返回行数。该子句无法用于 Update，调用时返回 ErrUpdateClauseIgnored。
func (w *UpdateWrapper[T]) Limit(n int64) *UpdateWrapper[T] {
	w.QueryWrapper.Limit(n)
	return w
}

// Offset 设置跳过的行数。该子句无法用于 Update，调用时返回 ErrUpdateClauseIgnored。
func (w *UpdateWrapper[T]) Offset(n int64) *UpdateWrapper[T] {
	w.QueryWrapper.Offset(n)
	return w
}

// ForUpdate 添加行级排他锁。该子句无法用于 Update，调用时返回 ErrUpdateClauseIgnored。
func (w *UpdateWrapper[T]) ForUpdate(opts ...LockOption) *UpdateWrapper[T] {
	w.QueryWrapper.ForUpdate(opts...)
	return w
}

// ForShare 添加行级共享锁。该子句无法用于 Update，调用时返回 ErrUpdateClauseIgnored。
func (w *UpdateWrapper[T]) ForShare(opts ...LockOption) *UpdateWrapper[T] {
	w.QueryWrapper.ForShare(opts...)
	return w
}

// Apply 注册对底层 *gorm.DB 的自定义处理函数。该回调不会在 Update 中执行，调用时返回 ErrUpdateClauseIgnored。
func (w *UpdateWrapper[T]) Apply(fn func(*gorm.DB) *gorm.DB) *UpdateWrapper[T] {
	w.QueryWrapper.Apply(fn)
	return w
}

// 以下为函数式条件写法：值类型 V 由选择器闭包的返回类型推断，类型不匹配时编译报错。例如：
//
//	gorm_max.Eq(w, func(u *User) string { return u.Name }, "tom")

// Eq 添加等于条件（函数式写法，值类型编译期校验）。
func Eq[T any, V any](w *QueryWrapper[T], sel func(*T) V, v V) *QueryWrapper[T] {
	return w.add(" = ?", func(u *T) any { return sel(u) }, v)
}

// Ne 添加不等于条件（函数式写法，值类型编译期校验）。
func Ne[T any, V any](w *QueryWrapper[T], sel func(*T) V, v V) *QueryWrapper[T] {
	return w.add(" <> ?", func(u *T) any { return sel(u) }, v)
}

// Gt 添加大于条件（函数式写法，值类型编译期校验）。
func Gt[T any, V any](w *QueryWrapper[T], sel func(*T) V, v V) *QueryWrapper[T] {
	return w.add(" > ?", func(u *T) any { return sel(u) }, v)
}

// Ge 添加大于等于条件（函数式写法，值类型编译期校验）。
func Ge[T any, V any](w *QueryWrapper[T], sel func(*T) V, v V) *QueryWrapper[T] {
	return w.add(" >= ?", func(u *T) any { return sel(u) }, v)
}

// Lt 添加小于条件（函数式写法，值类型编译期校验）。
func Lt[T any, V any](w *QueryWrapper[T], sel func(*T) V, v V) *QueryWrapper[T] {
	return w.add(" < ?", func(u *T) any { return sel(u) }, v)
}

// Le 添加小于等于条件（函数式写法，值类型编译期校验）。
func Le[T any, V any](w *QueryWrapper[T], sel func(*T) V, v V) *QueryWrapper[T] {
	return w.add(" <= ?", func(u *T) any { return sel(u) }, v)
}

// Like 添加包含匹配条件（函数式写法，值类型编译期校验）。
func Like[T any, V any](w *QueryWrapper[T], sel func(*T) V, kw string) *QueryWrapper[T] {
	return w.add(" LIKE ?", func(u *T) any { return sel(u) }, "%"+kw+"%")
}

// In 添加 IN 条件（函数式写法，值类型编译期校验）。
func In[T any, V any](w *QueryWrapper[T], sel func(*T) V, vals ...V) *QueryWrapper[T] {
	anyVals := make([]any, len(vals))
	for i, v := range vals {
		anyVals[i] = v
	}
	return w.In(func(u *T) any { return sel(u) }, anyVals...)
}
