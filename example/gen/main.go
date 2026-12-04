//go:build ignore

package main

import (
	"log"

	"github.com/Lookfukc/gorm-max/example/model"
	"github.com/Lookfukc/gorm-max/gormmaxgen"
)

// 在 example 目录下执行 `go generate ./...` 或 `go run ./gen/main.go` 生成字段定义。
func main() {
	if err := gormmaxgen.Generate(gormmaxgen.Config{
		Out:    "query/fields_gen.go",
		Models: []any{&model.User{}},
	}); err != nil {
		log.Fatal(err)
	}
}
