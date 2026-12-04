package gorm_max

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"time"

	"gorm.io/gorm/schema"
)

// Column 表示模型字段解析后的列元信息。
type Column struct {
	Name      string       // 数据库列名
	FieldName string       // 结构体字段名
	FieldType reflect.Type // 字段类型
}

type resolver struct {
	modelType reflect.Type
	table     string
	size      uintptr
	fields    []*schema.Field
	pk        *schema.Field
	offsets   map[uintptr]*schema.Field // 结构体相对偏移到字段的映射，用于指针选择器 O(1) 定位
}

type resolverKey struct {
	t     reflect.Type
	namer string
}

var (
	resolverCache sync.Map // map[resolverKey]*resolver
	timeType      = reflect.TypeOf(time.Time{})
)

func resolverOf[T any](namer schema.Namer) *resolver {
	var zero T
	t := reflect.TypeOf(zero)
	for t != nil && t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t == nil {
		panic("gorm_max: 无法确定模型类型,泛型参数不能是 nil 接口")
	}
	key := resolverKey{t: t, namer: namerKey(namer)}
	if v, ok := resolverCache.Load(key); ok {
		return v.(*resolver)
	}
	r := buildResolver(t, namer)
	resolverCache.Store(key, r)
	return r
}

// namerKey 为命名策略生成缓存键，区分同类型但不同配置的 NamingStrategy。
func namerKey(namer schema.Namer) string {
	if namer == nil {
		return ""
	}
	rv := reflect.ValueOf(namer)
	if rv.Kind() == reflect.Pointer {
		return fmt.Sprintf("%v@%p", rv.Type(), namer)
	}
	return fmt.Sprintf("%v@%#v", rv.Type(), namer)
}

func buildResolver(t reflect.Type, namer schema.Namer) *resolver {
	if namer == nil {
		namer = schema.NamingStrategy{}
	}
	s, err := schema.Parse(reflect.New(t).Interface(), &sync.Map{}, namer)
	if err != nil {
		panic(fmt.Sprintf("gorm_max: 解析模型 %v 失败: %v", t, err))
	}
	r := &resolver{modelType: t, table: s.Table, size: t.Size(), pk: s.PrioritizedPrimaryField, offsets: map[uintptr]*schema.Field{}}
	v := reflect.New(t).Elem()
	ctx := context.Background()
	base := v.Addr().Pointer()
	for _, f := range s.Fields {
		if f.DBName == "" {
			continue
		}
		r.fields = append(r.fields, f)
		if fv := f.ReflectValueOf(ctx, v); fv.IsValid() && fv.CanAddr() {
			if off := fv.Addr().Pointer(); off >= base && off-base < r.size {
				r.offsets[off-base] = f
			}
		}
	}
	return r
}

// resolve 将字段选择器闭包解析为对应列。
// 指针写法（return &u.Name）按内存偏移 O(1) 定位，值写法（return u.Name）回退至差分匹配。
func (r *resolver) resolve(sel any) *Column {
	if sel == nil {
		panic("gorm_max: 字段选择器不能为空")
	}
	sv := reflect.ValueOf(sel)
	if sv.Kind() != reflect.Func || sv.Type().NumIn() != 1 || sv.Type().NumOut() != 1 {
		panic("gorm_max: 字段选择器必须是 func(*T) X 形式的闭包")
	}
	if in := sv.Type().In(0); in.Kind() != reflect.Ptr || in.Elem() != r.modelType {
		panic(fmt.Sprintf("gorm_max: 字段选择器参数 %v 与模型 %v 不匹配", in, r.modelType))
	}
	temp := reflect.New(r.modelType)
	if out, ok := safeCall(sv, temp); ok {
		if out.Kind() == reflect.Interface && !out.IsNil() {
			out = out.Elem()
		}
		if out.Kind() == reflect.Ptr && !out.IsNil() {
			if off := out.Pointer() - temp.Pointer(); off < r.size {
				if f, hit := r.offsets[off]; hit {
					return columnOf(f)
				}
			}
		}
	}
	if f := r.diffMatch(sel); f != nil {
		return columnOf(f)
	}
	panic("gorm_max: 无法识别字段选择器,请确认闭包读写的是模型自身的列字段")
}

// diffMatch 通过向各字段注入不同哨兵值并比较闭包返回值来定位字段。
func (r *resolver) diffMatch(sel any) *schema.Field {
	sv := reflect.ValueOf(sel)
	var hits []*schema.Field
	for _, f := range r.fields {
		v1, v2 := reflect.New(r.modelType).Elem(), reflect.New(r.modelType).Elem()
		if !applyDistinct(v1, f, 1) || !applyDistinct(v2, f, 2) {
			continue
		}
		o1, ok1 := safeCall(sv, v1.Addr())
		o2, ok2 := safeCall(sv, v2.Addr())
		if ok1 && ok2 && !reflect.DeepEqual(o1.Interface(), o2.Interface()) {
			hits = append(hits, f)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0]
	case 0:
		return nil
	default:
		panic("gorm_max: 字段选择器影响了多个字段,无法唯一识别,建议改用指针写法 return &u.X")
	}
}

func safeCall(fn, arg reflect.Value) (out reflect.Value, ok bool) {
	defer func() {
		if recover() != nil {
			out, ok = reflect.Value{}, false
		}
	}()
	out = fn.Call([]reflect.Value{arg})[0]
	return out, true
}

func columnOf(f *schema.Field) *Column {
	return &Column{Name: f.DBName, FieldName: f.Name, FieldType: f.FieldType}
}

// pkValue 提取实体主键值，主键为零值或未定义时返回 false。
func (r *resolver) pkValue(entity any) (any, bool) {
	if r.pk == nil || entity == nil {
		return nil, false
	}
	v := reflect.ValueOf(entity)
	if v.Kind() == reflect.Ptr {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil, false
	}
	fv := r.pk.ReflectValueOf(context.Background(), v)
	if !fv.IsValid() || fv.IsZero() {
		return nil, false
	}
	return fv.Interface(), true
}

func applyDistinct(v reflect.Value, f *schema.Field, n int) bool {
	fv := f.ReflectValueOf(context.Background(), v)
	if !fv.IsValid() || !fv.CanSet() {
		return false
	}
	val, ok := distinctOfType(fv.Type(), n)
	if !ok {
		return false
	}
	fv.Set(val)
	return true
}

// distinctOfType 为指定类型构造第 n 个互异的哨兵值，供差分匹配使用。
func distinctOfType(t reflect.Type, n int) (reflect.Value, bool) {
	switch t.Kind() {
	case reflect.String:
		return reflect.ValueOf(fmt.Sprintf("#%d", n)), true
	case reflect.Bool:
		return reflect.ValueOf(n == 1), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return reflect.ValueOf(n).Convert(t), true
	case reflect.Float32, reflect.Float64:
		return reflect.ValueOf(float64(n) + 0.5).Convert(t), true
	case reflect.Ptr:
		p := reflect.New(t.Elem())
		if inner, ok := distinctOfType(t.Elem(), n); ok {
			p.Elem().Set(inner)
		}
		return p, true
	case reflect.Slice:
		return reflect.MakeSlice(t, n, n), true
	case reflect.Map:
		return reflect.MakeMapWithSize(t, n), true
	case reflect.Struct:
		if t == timeType {
			return reflect.ValueOf(time.Unix(int64(n), 0).UTC()), true
		}
		if t.ConvertibleTo(timeType) {
			return reflect.ValueOf(time.Unix(int64(n), 0).UTC()).Convert(t), true
		}
		for i := 0; i < t.NumField(); i++ {
			if !t.Field(i).IsExported() {
				continue
			}
			if inner, ok := distinctOfType(t.Field(i).Type, n); ok {
				sv := reflect.New(t).Elem()
				sv.Field(i).Set(inner)
				return sv, true
			}
		}
	}
	return reflect.Value{}, false
}
