package log

import (
	"bytes"
	"sync"
)

// 实时日志广播：挂在日志器写入路径上，写出的每一行都推给订阅者，
// 避免跟文件轮转或漏掉 console 输出场景。

// 环形缓冲保留的行数，客户端重连时用它补齐。
const hubRingSize = 512

// 单个订阅者的缓冲行数；满了就丢新行，不能因此卡住日志写入，
// 客户端靠序号发现缺口并重订阅补齐。
const hubSubscriberBuffer = 256

type LogLine struct {
	Seq  uint64 `json:"seq"`
	Text string `json:"text"`
}

type Hub struct {
	mu      sync.Mutex
	seq     uint64
	ring    []LogLine
	subs    map[*Subscription]struct{}
	pending bytes.Buffer
	closed  bool
}

func NewHub() *Hub {
	return &Hub{subs: make(map[*Subscription]struct{})}
}

// 把日志字节拆成行广播；实现 io.Writer，可直接挂在日志器输出链上。
func (h *Hub) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return len(p), nil
	}
	h.pending.Write(p)
	for {
		line, err := h.pending.ReadBytes('\n')
		if err != nil {
			// 没读到换行：这段留在缓冲里等下一段写完再拼。
			h.pending.Reset()
			h.pending.Write(line)
			break
		}
		h.publishLocked(string(bytes.TrimRight(line, "\r\n")))
	}
	return len(p), nil
}

func (h *Hub) publishLocked(text string) {
	h.seq++
	entry := LogLine{Seq: h.seq, Text: text}
	h.ring = append(h.ring, entry)
	if len(h.ring) > hubRingSize {
		h.ring = h.ring[len(h.ring)-hubRingSize:]
	}
	for sub := range h.subs {
		select {
		case sub.ch <- entry:
		default:
			// 订阅者缓冲满了：这行先不给它，客户端能靠序号跳变发现缺口。
		}
	}
}

type Subscription struct {
	hub    *Hub
	ch     chan LogLine
	missed bool
	closed bool
}

// 订阅日志行；cursor 是客户端已收到的最后序号（0 从头）。
// cursor 落在环形缓冲之外时带 missed 标记，客户端必须知道漏了行。
func (h *Hub) Subscribe(cursor uint64) *Subscription {
	h.mu.Lock()
	defer h.mu.Unlock()

	sub := &Subscription{hub: h, ch: make(chan LogLine, hubSubscriberBuffer)}
	oldest := uint64(0)
	if len(h.ring) > 0 {
		oldest = h.ring[0].Seq
	}
	if cursor > 0 && oldest > 0 && cursor+1 < oldest {
		sub.missed = true
	}
	for _, entry := range h.ring {
		if cursor == 0 || entry.Seq > cursor {
			select {
			case sub.ch <- entry:
			default:
			}
		}
	}
	h.subs[sub] = struct{}{}
	return sub
}

func (s *Subscription) Lines() <-chan LogLine { return s.ch }

func (s *Subscription) Missed() bool { return s.missed }

func (s *Subscription) Close() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	delete(s.hub.subs, s)
	close(s.ch)
}
