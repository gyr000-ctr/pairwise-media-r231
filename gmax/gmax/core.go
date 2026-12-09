package gmax

import "math"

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

// 解析状态。每个状态恰好消费一个字节，因此任意切分都不会改变
// 字节流被解释的方式——这是“任意切法与整条重算一致”的关键。
const (
	stVersion  byte = iota // 版本号
	stCount                // 计数字段（大端，宽度由版本决定）
	stBody                 // 载荷：4 字节小端有符号整数
	stChecksum             // v3 校验字节
	stSkip                 // 跳过超长记录的载荷
	stSkipSum              // 跳过超长 v3 记录的校验字节
)

// Parser 逐字节增量解析记录流。
//
// 全部状态都是定长标量：任何时刻都不缓存完整记录或整个分片，
// 解析器自身的工作内存与输入大小无关；out/errs 的后备数组只保留
// 单个 Feed 调用内已产出的结果，下一次 Feed 即被复用，不持续增长。
type Parser struct {
	st           byte
	ver          byte
	hdrLeft      int // 计数字段剩余字节
	cnt          int
	bodyLeft     int // 载荷剩余字节
	wordLeft     int // 当前元素已累计字节
	word         uint32
	mx           int32
	have         bool // 当前记录是否已见到元素（区分全负记录与空载荷）
	sum          byte // v3 载荷校验和
	skipLeft     int  // 跳过超长记录时当前元素的剩余字节（0..3）
	skipChecksum bool
	closed       bool
	errs         []ErrCode
	out          []float64
}

// New 构造解析器。
func New() *Parser {
	return &Parser{}
}

// Feed 喂入一段字节，返回本次解出的结果。
//
// 返回切片的后备数组归解析器所有并会在下次 Feed 时复用，调用方如需
// 保留结果应当先拷贝（测试中均立即 append 到自有切片）。
// 本函数永不返回非空 error、永不 panic：畸形记录只登记错误编号并跳过，
// 后续记录继续解析。
func (p *Parser) Feed(chunk []byte) ([]float64, error) {
	out := p.out[:0]

	for i := 0; i < len(chunk); i++ {
		b := chunk[i]
		switch p.st {
		case stVersion:
			w, ok := width(b)
			if !ok {
				// 坏版本号只占一个字节，下一字节重新按版本号解释。
				p.errs = append(p.errs, ErrVersion)
				continue
			}
			p.ver = b
			p.cnt = 0
			p.hdrLeft = w
			p.st = stCount

		case stCount:
			p.cnt = p.cnt<<8 | int(b)
			p.hdrLeft--
			if p.hdrLeft != 0 {
				break
			}
			if p.cnt > MaxCount {
				// 只按计数跳过相应字节，绝不按长度分配内存。
				// 以元素为单位计数（每元素 4 字节），避免大计数在
				// 32 位平台上 cnt*4 溢出。
				p.errs = append(p.errs, ErrTooLong)
				p.skipChecksum = p.ver == 3
				p.skipLeft = 4
				p.st = stSkip
				break
			}
			p.bodyLeft = p.cnt * 4
			p.wordLeft = 0
			p.word = 0
			p.have = false
			p.mx = 0
			p.sum = 0
			if p.bodyLeft == 0 {
				// 空载荷：v1/v2 立即出结果；v3 仍需消费校验字节。
				if p.ver == 3 {
					p.st = stChecksum
				} else {
					out = append(out, math.Inf(-1))
					p.st = stVersion
				}
			} else {
				p.st = stBody
			}

		case stBody:
			p.sum += b
			p.word |= uint32(b) << (uint(p.wordLeft) * 8)
			p.wordLeft++
			p.bodyLeft--
			if p.wordLeft == 4 {
				// 按有符号 int32 解释，负值与正值统一比较；
				// 首元素直接落位，避免把最大值初始化为 0 导致全负记录出错。
				v := int32(p.word)
				if !p.have || v > p.mx {
					p.mx = v
					p.have = true
				}
				p.word = 0
				p.wordLeft = 0
			}
			if p.bodyLeft == 0 {
				if p.ver == 3 {
					p.st = stChecksum
				} else {
					out = append(out, float64(p.mx))
					p.st = stVersion
				}
			}

		case stChecksum:
			if b != p.sum {
				// 校验不符：拒绝该记录，不出结果，流继续。
				p.errs = append(p.errs, ErrChecksum)
			} else if p.have {
				out = append(out, float64(p.mx))
			} else {
				out = append(out, math.Inf(-1))
			}
			p.st = stVersion

		case stSkip:
			// 跳过超长记录的载荷：cnt 为剩余元素数，skipLeft 为
			// 当前元素内剩余字节（0..3）。
			p.skipLeft--
			if p.skipLeft == 0 {
				p.cnt--
				if p.cnt == 0 {
					if p.skipChecksum {
						p.st = stSkipSum
					} else {
						p.st = stVersion
					}
				} else {
					p.skipLeft = 4
				}
			}

		case stSkipSum:
			// 消费被拒 v3 记录的校验字节。
			p.st = stVersion
		}
	}

	p.out = out
	return out, nil
}

// Close 结束解析。若仍有未完成的合法记录，登记一个截断错误；
// 被拒超长记录的残余数据缺失不再重复报错。重复调用是安全的。
func (p *Parser) Close() error {
	if p.closed {
		return nil
	}
	p.closed = true
	switch p.st {
	case stVersion, stSkip, stSkipSum:
		// 没有悬而未决的合法记录。
	default:
		p.errs = append(p.errs, ErrTrunc)
	}
	return nil
}

// Errors 返回错误编号序列（按记录流中的出现顺序）。
func (p *Parser) Errors() []ErrCode {
	return p.errs
}
