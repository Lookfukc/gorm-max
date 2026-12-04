package gorm_max

import (
	"strings"
	"time"
)

// FieldRef 定义类型化字段句柄的公共接口，供投影等接受任意类型字段的 API 使用。
type FieldRef interface {
	Column() string
}

// TypedField 绑定数据库列名与值类型 V，提供编译期类型校验的条件、赋值与排序方法。
type TypedField[V any] struct {
	col string
}

// Column 返回绑定的数据库列名。
func (f TypedField[V]) Column() string { return f.col }

func (f TypedField[V]) cond(op string, vals ...any) Cond {
	return Cond{op: op, col: f.col, vals: vals}
}

func (f TypedField[V]) Eq(v V) Cond { return f.cond(" = ?", v) }
func (f TypedField[V]) Ne(v V) Cond { return f.cond(" <> ?", v) }
func (f TypedField[V]) Gt(v V) Cond { return f.cond(" > ?", v) }
func (f TypedField[V]) Ge(v V) Cond { return f.cond(" >= ?", v) }
func (f TypedField[V]) Lt(v V) Cond { return f.cond(" < ?", v) }
func (f TypedField[V]) Le(v V) Cond { return f.cond(" <= ?", v) }

func (f TypedField[V]) IsNull() Cond    { return f.cond(" IS NULL") }
func (f TypedField[V]) IsNotNull() Cond { return f.cond(" IS NOT NULL") }

func (f TypedField[V]) In(vals ...V) Cond {
	if len(vals) == 0 {
		panic("gorm_max: In/NotIn 需要至少一个值")
	}
	return f.cond(" IN "+placeholders(len(vals)), anySlice(vals)...)
}

func (f TypedField[V]) NotIn(vals ...V) Cond {
	if len(vals) == 0 {
		panic("gorm_max: In/NotIn 需要至少一个值")
	}
	return f.cond(" NOT IN "+placeholders(len(vals)), anySlice(vals)...)
}

func (f TypedField[V]) Between(a, b V) Cond    { return f.cond(" BETWEEN ? AND ?", a, b) }
func (f TypedField[V]) NotBetween(a, b V) Cond { return f.cond(" NOT BETWEEN ? AND ?", a, b) }

// SetTo 生成赋值项（SET col = v）。
func (f TypedField[V]) SetTo(v V) SetItem { return SetItem{col: f.col, val: v} }

// Incr 生成整型自增赋值项（SET col = col + n），n 必须为正数。
func (f TypedField[V]) Incr(n int64) SetItem {
	if n <= 0 {
		panic("gorm_max: Incr 的 n 必须为正数(自减请用 Decr)")
	}
	return SetItem{col: f.col, incr: &incrAction{n: n}}
}

// Decr 生成整型自减赋值项（SET col = col - n），n 必须为正数。
func (f TypedField[V]) Decr(n int64) SetItem {
	if n <= 0 {
		panic("gorm_max: Decr 的 n 必须为正数(自增请用 Incr)")
	}
	return SetItem{col: f.col, incr: &incrAction{neg: true, n: n}}
}

// Asc 生成升序排序项。
func (f TypedField[V]) Asc() Order { return Order{col: f.col} }

// Desc 生成降序排序项。
func (f TypedField[V]) Desc() Order { return Order{col: f.col, desc: true} }

// 内置具体字段类型，使用独立定义类型以便为特定类型（如 StringField）挂载专属方法。
type (
	StringField struct{ TypedField[string] }
	IntField    struct{ TypedField[int] }
	Int8Field   struct{ TypedField[int8] }
	Int16Field  struct{ TypedField[int16] }
	Int32Field  struct{ TypedField[int32] }
	Int64Field  struct{ TypedField[int64] }

	UintField   struct{ TypedField[uint] }
	Uint8Field  struct{ TypedField[uint8] }
	Uint16Field struct{ TypedField[uint16] }
	Uint32Field struct{ TypedField[uint32] }
	Uint64Field struct{ TypedField[uint64] }

	Float32Field struct{ TypedField[float32] }
	Float64Field struct{ TypedField[float64] }
	BoolField    struct{ TypedField[bool] }
	TimeField    struct{ TypedField[time.Time] }
	BytesField   struct{ TypedField[[]byte] }
	GenericField struct{ TypedField[any] }
)

func NewString(col string) StringField   { return StringField{TypedField[string]{col}} }
func NewInt(col string) IntField         { return IntField{TypedField[int]{col}} }
func NewInt8(col string) Int8Field       { return Int8Field{TypedField[int8]{col}} }
func NewInt16(col string) Int16Field     { return Int16Field{TypedField[int16]{col}} }
func NewInt32(col string) Int32Field     { return Int32Field{TypedField[int32]{col}} }
func NewInt64(col string) Int64Field     { return Int64Field{TypedField[int64]{col}} }
func NewUint(col string) UintField       { return UintField{TypedField[uint]{col}} }
func NewUint8(col string) Uint8Field     { return Uint8Field{TypedField[uint8]{col}} }
func NewUint16(col string) Uint16Field   { return Uint16Field{TypedField[uint16]{col}} }
func NewUint32(col string) Uint32Field   { return Uint32Field{TypedField[uint32]{col}} }
func NewUint64(col string) Uint64Field   { return Uint64Field{TypedField[uint64]{col}} }
func NewFloat32(col string) Float32Field { return Float32Field{TypedField[float32]{col}} }
func NewFloat64(col string) Float64Field { return Float64Field{TypedField[float64]{col}} }
func NewBool(col string) BoolField       { return BoolField{TypedField[bool]{col}} }
func NewTime(col string) TimeField       { return TimeField{TypedField[time.Time]{col}} }
func NewBytes(col string) BytesField     { return BytesField{TypedField[[]byte]{col}} }
func NewAny(col string) GenericField     { return GenericField{TypedField[any]{col}} }

// NewTyped 为自定义类型 V 构造类型化字段句柄。
func NewTyped[V any](col string) TypedField[V] { return TypedField[V]{col: col} }

// Like 构造包含匹配条件（LIKE '%kw%'）。
func (f StringField) Like(kw string) Cond { return f.cond(" LIKE ?", "%"+kw+"%") }

// NotLike 构造反向包含匹配条件（NOT LIKE '%kw%'）。
func (f StringField) NotLike(kw string) Cond { return f.cond(" NOT LIKE ?", "%"+kw+"%") }

// LikeLeft 构造后缀匹配条件（LIKE '%suffix'）。
func (f StringField) LikeLeft(suffix string) Cond { return f.cond(" LIKE ?", "%"+suffix) }

// LikeRight 构造前缀匹配条件（LIKE 'prefix%'）。
func (f StringField) LikeRight(prefix string) Cond { return f.cond(" LIKE ?", prefix+"%") }

// Cond 表示类型化查询条件节点，由字段方法或 And/Or/Not 组合生成，通过 QueryWrapper.Where 挂载。
type Cond struct {
	op     string
	col    string
	vals   []any
	join   logic
	negate bool
	sub    []Cond
}

// Or 将多个条件以 OR 连接为一个分组。
func Or(conds ...Cond) Cond { return groupCond(logicOr, false, conds) }

// And 将多个条件以 AND 连接为一个显式分组。
func And(conds ...Cond) Cond { return groupCond(logicAnd, false, conds) }

// Not 将多个条件以 AND 连接并整体取反（NOT (...)）。
func Not(conds ...Cond) Cond { return groupCond(logicAnd, true, conds) }

func groupCond(join logic, negate bool, conds []Cond) Cond {
	if len(conds) == 0 {
		panic("gorm_max: 条件组不能为空")
	}
	return Cond{join: join, negate: negate, sub: conds}
}

// SetItem 表示类型化更新赋值项，通过 UpdateWrapper.SetItems 挂载。
type SetItem struct {
	col  string
	val  any
	incr *incrAction
}

// Order 表示类型化排序项，通过 QueryWrapper.Order 挂载。
type Order struct {
	col  string
	desc bool
}

func placeholders(n int) string {
	return "(" + strings.TrimSuffix(strings.Repeat("?,", n), ",") + ")"
}

func anySlice[E any](s []E) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}
