package gsum

import "errors"

// MaxCount 是单条记录允许的最大元素数。
const MaxCount = 256

// ErrCode 是错误编号。
type ErrCode int

// 错误编号表。
const (
	ErrTooLong  ErrCode = 1
	ErrChecksum ErrCode = 2
	ErrVersion  ErrCode = 3
	ErrTrunc    ErrCode = 4
)

// errTrunc 是 Close 在流结束时仍有未完成记录时返回的错误。
var errTrunc = errors.New("gsum: truncated record")

// 解析器状态。每次状态转移只依赖已读字节，与 Feed 的切分方式无关。
const (
	stSync  uint8 = iota // 等待下一条记录的版本号
	stCount              // 读取长度字段
	stBody               // 读取 count 个 uint32 元素（小端）
	stSum                // 版本 3：读取校验字节
	stSkip               // 跳过一条超长记录的载荷
)

// Parser 逐字节增量解析记录流。
type Parser struct {
	state uint8

	ver byte
	w   int    // 长度字段宽度（字节）
	cnt uint64 // 当前记录声明的元素数
	pos int    // 已读长度字段字节数

	idx    int    // 已读元素数
	cur    uint32 // 正在拼装的元素
	curPos int    // cur 已填充字节数
	sum    float64
	csum   uint32 // 载荷字节和，用于版本 3 校验

	skip uint64 // 待跳过的字节数（超长记录）

	closed bool
	errs   []ErrCode
}

func width(ver byte) (int, bool) {
	switch ver {
	case 1:
		return 1, true
	case 2:
		return 2, true
	case 3:
		return 4, true
	}
	return 0, false
}

// New 构造解析器。
func New() *Parser {
	return &Parser{}
}

func (p *Parser) addErr(c ErrCode) {
	p.errs = append(p.errs, c)
}

// begin 在长度字段读完后依据最长上限建立记录状态。
func (p *Parser) begin() {
	if p.cnt > MaxCount {
		p.addErr(ErrTooLong)
		p.skip = p.cnt * 4
		if p.ver == 3 {
			p.skip++
		}
		p.state = stSkip
		return
	}
	p.idx = 0
	p.cur = 0
	p.curPos = 0
	p.sum = 0
	p.csum = 0
	if p.cnt == 0 {
		if p.ver == 3 {
			p.state = stSum
		} else {
			p.state = stSync
		}
		return
	}
	p.state = stBody
}

// finish 结束一条载荷完整的记录。
func (p *Parser) finish(out *[]float64) {
	if p.ver == 3 {
		p.state = stSum
		return
	}
	*out = append(*out, p.sum)
	p.state = stSync
}

// Feed 喂入一段字节，返回本次解出的结果。
func (p *Parser) Feed(chunk []byte) ([]float64, error) {
	var out []float64
	i := 0
	for i < len(chunk) {
		switch p.state {
		case stSync:
			p.ver = chunk[i]
			i++
			w, ok := width(p.ver)
			if !ok {
				// 无法得知该记录的任何长度信息，只丢弃这个字节并从下一个字节重新同步。
				p.addErr(ErrVersion)
				continue
			}
			p.w = w
			p.cnt = 0
			p.pos = 0
			p.state = stCount

		case stCount:
			for p.pos < p.w && i < len(chunk) {
				p.cnt = p.cnt<<8 | uint64(chunk[i])
				p.pos++
				i++
			}
			if p.pos == p.w {
				p.begin()
				// 空载荷的非版本 3 记录没有可读的载荷字节，读完长度字段即完成。
				if p.cnt == 0 && p.ver != 3 {
					out = append(out, p.sum)
				}
			}

		case stBody:
			b := chunk[i]
			i++
			p.csum += uint32(b)
			p.cur |= uint32(b) << (8 * p.curPos)
			p.curPos++
			if p.curPos == 4 {
				p.sum += float64(p.cur)
				p.cur = 0
				p.curPos = 0
				p.idx++
				if p.idx == int(p.cnt) {
					p.finish(&out)
				}
			}

		case stSum:
			b := chunk[i]
			i++
			if byte(p.csum) == b {
				out = append(out, p.sum)
			} else {
				p.addErr(ErrChecksum)
			}
			p.state = stSync

		case stSkip:
			if p.skip == 0 {
				p.state = stSync
				continue
			}
			avail := uint64(len(chunk) - i)
			if avail <= p.skip {
				p.skip -= avail
				i = len(chunk)
			} else {
				i += int(p.skip)
				p.skip = 0
				p.state = stSync
			}
		}
	}
	return out, nil
}

// Close 结束解析并给出截断错误。
func (p *Parser) Close() error {
	if p.closed {
		return nil
	}
	p.closed = true
	// 超长记录在头部已判错，其载荷按声明长度跳过，流在此处结束不再重复报截断。
	if p.state != stSync && p.state != stSkip {
		p.addErr(ErrTrunc)
		return errTrunc
	}
	return nil
}

// Errors 返回错误编号序列。
func (p *Parser) Errors() []ErrCode {
	return p.errs
}
