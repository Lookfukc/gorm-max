package gorm_max

// DefaultPageSize 为 Page.Size 未指定（<= 0）时的默认每页条数。
const DefaultPageSize = 10

// Page 表示分页请求参数。
// Current 从 1 开始，小于 1 时自动规范为 1；Size 小于 1 时使用 DefaultPageSize。
type Page struct {
	Current int64
	Size    int64
}

func (p *Page) normalized() Page {
	np := Page{Current: p.Current, Size: p.Size}
	if np.Current < 1 {
		np.Current = 1
	}
	if np.Size < 1 {
		np.Size = DefaultPageSize
	}
	return np
}

func (p *Page) offset() int64 {
	np := p.normalized()
	return (np.Current - 1) * np.Size
}

// PageResult 表示分页查询结果。
type PageResult[T any] struct {
	Records []*T
	Total   int64
	Current int64
	Size    int64
	Pages   int64
}
