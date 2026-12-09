package gcount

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

// 解析状态。
const (
	stVer   = iota // 等待版本字节
	stCnt          // 读取计数字段（大端，宽度由版本决定）
	stBody         // 扫描记录体，累计校验和
	stCksum        // 等待 v3 校验字节
	stSkip         // 跳过被拒绝记录的声明负载
)

// Parser 逐字节增量解析记录流。
//
// 记录格式：1 字节版本（1/2/3），随后是按版本定宽（1/2/4 字节）
// 的大端元素计数，随后是计数个 4 字节小端元素；v3 记录末尾另有
// 1 字节校验（记录体全部字节之和模 256）。解析器只保存定长状态，
// 不缓存记录体，因此内存占用与记录大小无关。
type Parser struct {
	state   int
	ver     byte
	cnt     uint64 // 当前记录声明的元素数
	cntNeed int    // 计数字段剩余字节数
	remain  uint64 // 记录体（或跳过区）剩余字节数
	sum     byte   // v3 校验和累加器
	errs    []ErrCode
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

// Feed 喂入一段字节，返回本次解出的结果（每条有效记录一个元素条数）。
// 坏记录按编号记入 Errors，解析从下一记录继续，不会中断。
func (p *Parser) Feed(chunk []byte) ([]float64, error) {
	var out []float64
	for _, b := range chunk {
		switch p.state {
		case stVer:
			w, ok := width(b)
			if !ok {
				p.errs = append(p.errs, ErrVersion)
				continue
			}
			p.ver = b
			p.cnt = 0
			p.cntNeed = w
			p.state = stCnt
		case stCnt:
			p.cnt = p.cnt<<8 | uint64(b)
			p.cntNeed--
			if p.cntNeed > 0 {
				continue
			}
			if p.cnt > MaxCount {
				// 记录被拒绝；按声明长度跳过其负载以重新对齐，
				// 跳过区本身在 Close 时不算截断。
				p.errs = append(p.errs, ErrTooLong)
				p.remain = p.cnt * 4
				if p.ver == 3 {
					p.remain++
				}
				p.state = stSkip
				continue
			}
			p.remain = p.cnt * 4
			p.sum = 0
			if p.remain == 0 {
				p.finishBody(&out)
			} else {
				p.state = stBody
			}
		case stBody:
			p.sum += b
			p.remain--
			if p.remain == 0 {
				p.finishBody(&out)
			}
		case stCksum:
			if b != p.sum {
				p.errs = append(p.errs, ErrChecksum)
			} else {
				out = append(out, float64(p.cnt))
			}
			p.state = stVer
		case stSkip:
			p.remain--
			if p.remain == 0 {
				p.state = stVer
			}
		}
	}
	return out, nil
}

// finishBody 在记录体读完时收尾：v3 需再校验一字节，其余直接产出。
func (p *Parser) finishBody(out *[]float64) {
	if p.ver == 3 {
		p.state = stCksum
		return
	}
	*out = append(*out, float64(p.cnt))
	p.state = stVer
}

// Close 结束解析。若有效记录读到一半，记录截断错误并返回非 nil error；
// 已拒绝记录的跳过区未走完不算截断。
func (p *Parser) Close() error {
	defer func() { p.state = stVer }()
	if p.state == stCnt || p.state == stBody || p.state == stCksum {
		p.errs = append(p.errs, ErrTrunc)
		return errors.New("gcount: truncated record at close")
	}
	return nil
}

// Errors 返回错误编号序列。
func (p *Parser) Errors() []ErrCode {
	return p.errs
}
