package gorm_max

import (
	"reflect"
	"testing"
	"time"
)

// JSONTime 命名时间类型：模拟主工程的 common.JSONTime（type JSONTime time.Time）
type JSONTime time.Time

// StructCol 自定义结构体列类型：模拟其他结构体列字段
type StructCol struct {
	Code int
}

// 哨兵模型：覆盖各类"结构性"列字段
type specModel struct {
	ID         uint `gorm:"primaryKey"`
	Name       string
	CreatedAt  JSONTime  `gorm:"column:created_at"`
	Deadline   *JSONTime `gorm:"column:deadline"`
	Status     StructCol `gorm:"column:status;serializer:json"`
	Ignored    string    `gorm:"-"`
	unexported int       // 非导出,不参与
}

// 指针写法：全部结构性列字段必须能解析（回归 Bug1：Struct 字段曾被快速路径拒绝）
func TestResolvePointerStyleStructFields(t *testing.T) {
	r := resolverOf[specModel](nil)

	cases := []struct {
		name string
		sel  func(m *specModel) any
		want string
	}{
		{"JSONTime 列", func(m *specModel) any { return &m.CreatedAt }, "created_at"},
		{"*JSONTime 列", func(m *specModel) any { return &m.Deadline }, "deadline"},
		{"Struct 列", func(m *specModel) any { return &m.Status }, "status"},
		{"标量列-字符串", func(m *specModel) any { return &m.Name }, "name"},
		{"标量列-主键", func(m *specModel) any { return &m.ID }, "id"},
	}

	for _, c := range cases {
		col := r.resolve(c.sel)
		if col.Name != c.want {
			t.Errorf("%s: 解析列名 got %q want %q", c.name, col.Name, c.want)
		}
	}
}

// 值写法：JSONTime 字段必须能差分识别（回归 Bug2：命名时间类型哨兵生成失败）
func TestResolveValueStyleNamedTimeField(t *testing.T) {
	r := resolverOf[specModel](nil)

	col := r.resolve(func(m *specModel) any { return m.CreatedAt })
	if col.Name != "created_at" {
		t.Errorf("值写法 JSONTime: got %q want created_at", col.Name)
	}

	col = r.resolve(func(m *specModel) any { return *m.Deadline })
	if col.Name != "deadline" {
		t.Errorf("值写法 *JSONTime: got %q want deadline", col.Name)
	}
}

// 值写法：自定义结构体列（有导出字段可差分）
func TestResolveValueStyleStructField(t *testing.T) {
	r := resolverOf[specModel](nil)
	col := r.resolve(func(m *specModel) any { return m.Status })
	if col.Name != "status" {
		t.Errorf("值写法 Struct: got %q want status", col.Name)
	}
}

// Wrapper 全链路：JSONTime 字段的 Eq/OrderBy/Select/GroupBy/Set 不 panic 且 SQL 正确
func TestWrapperAPIThroughStructFields(t *testing.T) {
	w := NewQuery[specModel]().
		Eq(func(m *specModel) any { return &m.Name }, "tom").
		Gt(func(m *specModel) any { return &m.CreatedAt }, time.Now()).
		OrderByDesc(func(m *specModel) any { return &m.CreatedAt }).
		Select(func(m *specModel) any { return &m.CreatedAt }, func(m *specModel) any { return &m.Name }).
		GroupBy(func(m *specModel) any { return &m.Status })

	sql, args := w.buildSQL()
	if sql == "" || len(args) < 2 {
		t.Fatalf("条件 SQL 生成异常: %q %v", sql, args)
	}
	// 列名与排序
	if got := w.buildOrderSQL(); len(got) != 1 {
		t.Fatalf("排序项应 1 个: %v", got)
	}
	// 投影含 created_at
	selSQL := w.buildSelectSQL()
	if !containsStr(selSQL, "created_at") {
		t.Errorf("投影缺 created_at: %q", selSQL)
	}
	// 分组含 status
	grpSQL := w.buildGroupSQL()
	if !containsStr(grpSQL, "status") {
		t.Errorf("分组缺 status: %q", grpSQL)
	}
}

// UpdateWrapper.Set 走 struct 字段选择器
func TestUpdateWrapperSetThroughStructField(t *testing.T) {
	uw := NewUpdate[specModel]().
		Set(func(m *specModel) any { return &m.Deadline }, time.Now()).
		Eq(func(m *specModel) any { return &m.ID }, 1)

	m := uw.setsMap()
	if len(m) != 1 {
		t.Fatalf("SET 项应 1 个: %v", m)
	}
	if _, ok := m["deadline"]; !ok {
		t.Fatalf("SET 列应为 deadline: %v", m)
	}
}

// 关联/忽略字段：指针写法不应误命中（安全回归）
type assocModel struct {
	ID     uint `gorm:"primaryKey"`
	Name   string
	ProfID uint       // belongs-to 外键
	Prof   *specModel // 关联字段(有合法外键,无 DBName)
}

func TestResolveDoesNotMisidentifyAssociation(t *testing.T) {
	r := resolverOf[assocModel](nil)

	// 关联字段指针不在 offsets 表,应走差分后失败 panic(而非误命中某列)
	defer func() {
		if recover() == nil {
			t.Fatal("关联字段闭包应 panic(无法解析),却误命中了")
		}
	}()
	r.resolve(func(m *assocModel) any { return &m.Prof })
}

// offsets 表完整性:JSONTime 列字段确实登记
func TestOffsetsIncludeStructColumns(t *testing.T) {
	r := resolverOf[specModel](nil)
	found := false
	for _, f := range r.fields {
		if f.DBName == "created_at" {
			found = true
		}
	}
	if !found {
		t.Fatal("fields 列表缺 created_at 列")
	}
	if len(r.offsets) == 0 {
		t.Fatal("offsets 表为空")
	}
}

// 命名时间类型哨兵：distinctOfType 直接验证
func TestDistinctOfTypeNamedTime(t *testing.T) {
	jt := reflect.TypeOf(JSONTime{})
	v1, ok1 := distinctOfType(jt, 1)
	v2, ok2 := distinctOfType(jt, 2)
	if !ok1 || !ok2 {
		t.Fatal("JSONTime 哨兵生成失败")
	}
	if v1.Interface() == v2.Interface() {
		t.Fatal("两个哨兵值不应相等")
	}
	// 标准时间类型
	tt := timeType
	v3, ok3 := distinctOfType(tt, 1)
	if !ok3 || !v3.CanInterface() {
		t.Fatal("time.Time 哨兵生成失败")
	}
	// 含导出字段的结构体
	st := reflect.TypeOf(StructCol{})
	v4, ok4 := distinctOfType(st, 1)
	if !ok4 {
		t.Fatal("StructCol 哨兵生成失败")
	}
	_ = v4
}

// 无导出字段的结构体:哨兵生成明确失败(不崩)
func TestDistinctOfTypeNoExportedFields(t *testing.T) {
	type opaque struct {
		x int
	}
	if _, ok := distinctOfType(reflect.TypeOf(opaque{}), 1); ok {
		t.Fatal("无导出字段的结构体不应生成哨兵")
	}
}

func containsStr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// 编译期保持模型与字段引用(防误删)
var _ = specModel{unexported: 0}
