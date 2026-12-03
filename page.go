package gorm_max

// Page 分页参数,Current 从 1 开始。
// Size <= 0 视为未设置,SelectPage 会兜底为默认 10;Current < 1 兜底为 1。
type Page struct {
	Current int64
	Size    int64
}

// DefaultPageSize Size 未设置(<= 0)时的默认页大小。
const DefaultPageSize = 10

// normalized 返回修正后的分页参数(不改动调用方传入的结构体)。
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

// PageResult 分页结果。
type PageResult[T any] struct {
	Records []*T
	Total   int64
	Current int64
	Size    int64
	Pages   int64
}
