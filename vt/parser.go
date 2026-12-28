package vt

import "bytes"

const maxOSC = 8192

// maxImageString bounds OSC 1337, DCS and assembled Kitty payloads.
const maxImageString = 64 << 20

// Action receives parsed terminal events. Slice arguments are only valid for
// the duration of the callback. Implementations must copy data they retain.
type Action interface {
	Print(r rune)
	Execute(b byte)
	CSI(params *Params, prefix byte, inter []byte, final byte)
	ESC(inter []byte, final byte)
	OSC(data []byte)
	// DCS receives a complete device control string: parameters, final
	// byte and payload, without the introducer and terminator.
	DCS(data []byte)
}

type parserState uint8

const (
	stateGround parserState = iota
	stateEscape
	stateEscapeInter
	stateCSIEntry
	stateCSIParam
	stateCSIInter
	stateCSIIgnore
	stateOSCString
	stateOSCEsc
	stateDCS
	stateDCSEsc
	stateString
	stateStringEsc
)

// Parser is an incremental ANSI/VT state machine. It is allocation-free in
// the steady state: parameters live in fixed arrays, OSC payloads reuse a
// growable buffer and UTF-8 decoding is incremental.
type Parser struct {
	act      Action
	state    parserState
	params   Params
	prefix   byte
	inter    [2]byte
	interLen int
	curVal   int
	curSet   bool
	osc      []byte
	oscOver  bool
	dcs      []byte
	dcsOver  bool
	apc      bool // APC shares DCS framing, but has a much smaller limit
	paused   bool // terminal is awaiting an image decode
	utf8     UTF8Decoder
}

// NewParser creates a parser that dispatches to act.
func NewParser(act Action) *Parser {
	p := &Parser{act: act, osc: make([]byte, 0, 256)}
	return p
}

// Reset returns the parser to ground state, discarding partial sequences.
func (p *Parser) Reset() {
	p.state = stateGround
	p.params.Reset()
	p.prefix = 0
	p.interLen = 0
	p.curVal = 0
	p.curSet = false
	p.resetOSC()
	p.dcs, p.dcsOver, p.apc = nil, false, false
	p.utf8.Reset()
}

// Feed processes a chunk of bytes.
func (p *Parser) Feed(data []byte) {
	p.feed(data)
}

// feed returns the unconsumed tail when an image action suspends parsing.
func (p *Parser) feed(data []byte) []byte {
	for i := 0; i < len(data); i++ {
		b := data[i]
		if p.state == stateGround {
			if b < 0x80 {
				if p.utf8.InProgress() {
					p.utf8.Reset()
					p.act.Print(0xFFFD)
				}
				switch {
				case b == 0x1b:
					p.enterEscape()
				case b == 0x18 || b == 0x1a:
					// CAN/SUB cancel and are not executed.
				case b == 0x7f:
					// DEL is ignored in ground state.
				case b < 0x20:
					p.act.Execute(b)
				default:
					p.act.Print(rune(b))
				}
				continue
			}
			// Decode a run of non-ASCII bytes. Control bytes are handled by
			// the outer loop so malformed sequences cannot swallow them.
			start := i
			for i+1 < len(data) && data[i+1] >= 0x80 {
				i++
			}
			p.utf8.Feed(data[start:i+1], p.emitRune)
			continue
		}
		if p.state == stateOSCString || p.state == stateDCS {
			// Copy string payloads up to the next control byte in one go;
			// images can be megabytes long.
			j := i
			for j < len(data) && !stringControl(data[j]) {
				j++
			}
			if j > i {
				p.appendString(data[i:j])
				i = j - 1
				continue
			}
		}
		p.step(b)
		if p.paused {
			return data[i+1:]
		}
	}
	return nil
}

// isImageOSC reports whether the OSC string osc+more starts with "1337;".
func isImageOSC(osc, more []byte) bool {
	const prefix = "1337;"
	head := osc
	if len(head) < len(prefix) {
		head = append(append(make([]byte, 0, len(prefix)), osc...), more[:min(len(more), len(prefix)-len(osc))]...)
	}
	return bytes.HasPrefix(head, []byte(prefix))
}

func stringControl(b byte) bool { return b == 0x1b || b == 0x07 || b == 0x18 || b == 0x1a }

func (p *Parser) appendString(b []byte) {
	if p.state == stateDCS {
		if p.dcsOver {
			return
		}
		limit := maxImageString
		if p.apc {
			limit = maxKittyAPC
		}
		if len(b) > limit-len(p.dcs) {
			p.dcsOver = true
			if p.apc { // retain the header for an error reply
				p.dcs = append(p.dcs, b[:limit-len(p.dcs)]...)
			} else {
				p.dcs = nil
			}
			return
		}
		p.dcs = append(p.dcs, b...)
		return
	}
	if p.oscOver {
		return
	}
	limit := maxOSC
	if len(p.osc)+len(b) > maxOSC && isImageOSC(p.osc, b) {
		limit = maxImageString
	}
	if len(p.osc)+len(b) > limit {
		p.oscOver = true
		p.osc = nil
		return
	}
	p.osc = append(p.osc, b...)
}

func (p *Parser) emitRune(r rune) {
	switch {
	case r == 0x9B:
		p.params.Reset()
		p.prefix = 0
		p.interLen = 0
		p.state = stateCSIEntry
	case r == 0x9D:
		p.osc = p.osc[:0]
		p.oscOver = false
		p.state = stateOSCString
	case r == 0x9C:
		p.state = stateGround
	case r < 0x20 || (r >= 0x7F && r < 0xA0):
		p.act.Execute(byte(r))
	default:
		p.act.Print(r)
	}
}

func (p *Parser) enterEscape() {
	p.state = stateEscape
	p.interLen = 0
	p.prefix = 0
	p.curVal = 0
	p.curSet = false
}

func (p *Parser) step(b byte) {
	switch b {
	case 0x18, 0x1a: // CAN / SUB cancel
		p.state = stateGround
		p.finishString(false)
		p.resetOSC()
		p.params.Reset()
		p.interLen = 0
		p.prefix = 0
		p.curVal = 0
		p.curSet = false
		return
	case 0x1b:
		if p.state == stateOSCString {
			p.state = stateOSCEsc
		} else if p.state == stateString {
			p.state = stateStringEsc
		} else if p.state == stateDCS {
			p.state = stateDCSEsc
		} else {
			if p.state == stateDCSEsc {
				p.finishString(false)
			} else if p.state == stateOSCEsc {
				p.resetOSC()
			}
			p.enterEscape()
		}
		return
	}
	if b == 0x07 && p.state == stateOSCString {
		p.dispatchOSC()
		return
	}
	switch p.state {
	case stateEscape:
		p.stepEscape(b)
	case stateEscapeInter:
		p.stepEscapeInter(b)
	case stateCSIEntry:
		p.stepCSIEntry(b)
	case stateCSIParam:
		p.stepCSIParam(b)
	case stateCSIInter:
		p.stepCSIInter(b)
	case stateCSIIgnore:
		if b < 0x20 {
			if b != 0x7f {
				p.act.Execute(b)
			}
		} else if b >= 0x40 && b <= 0x7E {
			p.state = stateGround
		}
	case stateOSCString:
		p.appendString([]byte{b})
	case stateOSCEsc:
		if b == '\\' {
			p.dispatchOSC()
		} else {
			p.dispatchOSC()
			p.enterEscape()
			p.step(b)
		}
	case stateDCS:
		// Control bytes inside DCS (BEL, CR, LF) are part of the payload.
		p.appendString([]byte{b})
	case stateDCSEsc:
		if b == '\\' {
			p.state = stateGround
			p.finishString(true)
		} else {
			// ESC aborts the string and starts a new sequence.
			p.finishString(false)
			p.enterEscape()
			p.step(b)
		}
	case stateString:
		// SOS/PM payloads are ignored; wait for ST.
	case stateStringEsc:
		if b == '\\' {
			p.state = stateGround
		} else {
			p.state = stateString
		}
	}
}

func (p *Parser) stepEscape(b byte) {
	if b < 0x20 {
		if b != 0x7f {
			p.act.Execute(b)
		}
		return
	}
	switch {
	case b >= 0x20 && b <= 0x2F:
		p.interLen = 0
		p.inter[p.interLen] = b
		p.interLen++
		p.state = stateEscapeInter
	case b == '[':
		p.params.Reset()
		p.prefix = 0
		p.interLen = 0
		p.curVal = 0
		p.curSet = false
		p.state = stateCSIEntry
	case b == ']':
		p.osc = p.osc[:0]
		p.oscOver = false
		p.state = stateOSCString
	case b == 'P' || b == '_':
		p.dcs, p.dcsOver, p.apc = nil, false, b == '_'
		p.state = stateDCS
	case b == 'X' || b == '^':
		p.state = stateString
	case b >= 0x30 && b <= 0x7E:
		p.act.ESC(p.inter[:p.interLen], b)
		p.state = stateGround
	default:
		p.state = stateGround
	}
}

func (p *Parser) stepEscapeInter(b byte) {
	if b < 0x20 {
		if b != 0x7f {
			p.act.Execute(b)
		}
		return
	}
	if b >= 0x20 && b <= 0x2F {
		if p.interLen < len(p.inter) {
			p.inter[p.interLen] = b
			p.interLen++
		}
		return
	}
	if b >= 0x30 && b <= 0x7E {
		p.act.ESC(p.inter[:p.interLen], b)
	}
	p.state = stateGround
}

func (p *Parser) stepCSIEntry(b byte) {
	if b < 0x20 {
		if b != 0x7f {
			p.act.Execute(b)
		}
		return
	}
	switch {
	case (b >= '0' && b <= '9') || b == ';' || b == ':':
		p.state = stateCSIParam
		p.stepCSIParam(b)
	case b >= 0x3C && b <= 0x3F:
		p.prefix = b
		p.state = stateCSIParam
	case b >= 0x20 && b <= 0x2F:
		p.interLen = 0
		p.inter[p.interLen] = b
		p.interLen++
		p.state = stateCSIInter
	case b >= 0x40 && b <= 0x7E:
		p.dispatchCSI(b)
	}
}

func (p *Parser) ensureGroup() {
	if p.params.NGroups == 0 {
		p.params.newGroup()
	}
}

func (p *Parser) flushValue() {
	if p.params.NGroups == 0 {
		return
	}
	if p.curSet {
		p.params.addValue(p.curVal)
	} else {
		p.params.addValue(-1)
	}
	p.curVal = 0
	p.curSet = false
}

func (p *Parser) stepCSIParam(b byte) {
	if b < 0x20 {
		if b != 0x7f {
			p.act.Execute(b)
		}
		return
	}
	switch {
	case b >= '0' && b <= '9':
		p.ensureGroup()
		p.curVal = p.curVal*10 + int(b-'0')
		if p.curVal > 999999 {
			p.curVal = 999999
		}
		p.curSet = true
	case b == ';':
		p.ensureGroup()
		p.flushValue()
		p.params.newGroup()
	case b == ':':
		p.ensureGroup()
		p.flushValue()
	case b >= 0x3C && b <= 0x3F:
		// Private markers are only valid at CSI entry; ignore elsewhere.
	case b >= 0x20 && b <= 0x2F:
		if p.interLen < len(p.inter) {
			p.inter[p.interLen] = b
			p.interLen++
		}
		p.state = stateCSIInter
	case b >= 0x40 && b <= 0x7E:
		p.flushValue()
		p.dispatchCSI(b)
	}
}

func (p *Parser) stepCSIInter(b byte) {
	if b < 0x20 {
		if b != 0x7f {
			p.act.Execute(b)
		}
		return
	}
	switch {
	case b >= 0x20 && b <= 0x2F:
		if p.interLen < len(p.inter) {
			p.inter[p.interLen] = b
			p.interLen++
		}
	case b >= 0x40 && b <= 0x7E:
		p.flushValue()
		p.dispatchCSI(b)
	default:
		// Intermediate bytes followed by anything else make the sequence
		// invalid; consume until a final byte.
		p.state = stateCSIIgnore
	}
}

func (p *Parser) dispatchCSI(final byte) {
	p.state = stateGround
	p.act.CSI(&p.params, p.prefix, p.inter[:p.interLen], final)
	p.prefix = 0
	p.interLen = 0
	p.curVal = 0
	p.curSet = false
}

func (p *Parser) dispatchOSC() {
	p.state = stateGround
	if !p.oscOver {
		p.act.OSC(p.osc)
	}
	p.resetOSC()
}

func (p *Parser) resetOSC() {
	if cap(p.osc) > maxOSC {
		p.osc = nil
	}
	p.osc = p.osc[:0]
	p.oscOver = false
}

func (p *Parser) finishString(complete bool) {
	if p.apc {
		// Keep Action compatible with parsers that don't implement graphics.
		if a, ok := p.act.(interface{ kittyGraphics([]byte, bool) }); ok && len(p.dcs) > 0 && p.dcs[0] == 'G' {
			if !complete {
				a.kittyGraphics(nil, false)
			} else {
				a.kittyGraphics(p.dcs[1:], p.dcsOver)
			}
		}
	} else if complete && !p.dcsOver {
		p.act.DCS(p.dcs)
	}
	p.dcs, p.dcsOver, p.apc = nil, false, false
}
