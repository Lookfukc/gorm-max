package gorm_max

import (
	"testing"

	"gorm.io/gorm/schema"
)

func TestResolverCacheKeyDistinguishesNamerConfigs(t *testing.T) {
	m1 := NewMapper[cacheModel](nil, WithNamer(schema.NamingStrategy{TablePrefix: "a_"}))
	m2 := NewMapper[cacheModel](nil, WithNamer(schema.NamingStrategy{TablePrefix: "b_"}))

	if m1.res.table != "a_cache_models" {
		t.Errorf("m1 表名 got %q want a_cache_models", m1.res.table)
	}
	if m2.res.table != "b_cache_models" {
		t.Errorf("m2 表名 got %q want b_cache_models", m2.res.table)
	}
	if m1.res == m2.res {
		t.Fatal("不同配置的 namer 不应共享 resolver")
	}
}

func TestResolverCacheHitsSameNamerInstance(t *testing.T) {
	ns := &schema.NamingStrategy{TablePrefix: "c_"}
	m1 := NewMapper[cacheModel](nil, WithNamer(ns))
	m2 := NewMapper[cacheModel](nil, WithNamer(ns))
	if m1.res != m2.res {
		t.Fatal("同一 namer 实例应命中缓存")
	}
}

func TestResolverCacheValueNamerSameConfig(t *testing.T) {
	m1 := NewMapper[cacheModel](nil, WithNamer(schema.NamingStrategy{}))
	m2 := NewMapper[cacheModel](nil, WithNamer(schema.NamingStrategy{}))
	if m1.res != m2.res {
		t.Fatal("等价配置的值类型 namer 应命中缓存")
	}
}

type cacheModel struct {
	ID   uint `gorm:"primaryKey"`
	Name string
}
