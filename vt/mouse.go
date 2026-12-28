package vt

import "strconv"

// EncodeMouse encodes a mouse event for the active tracking mode. button is
// the X11 button number (1 left, 2 middle, 3 right, 4 wheel up, 5 wheel down;
// 0 for motion without a button). x and y are 1-based cell coordinates. mods
// uses bit 0 shift, bit 1 alt, bit 2 ctrl.
func (t *Terminal) EncodeMouse(x, y int, button uint8, press, motion bool, mods uint8) []byte {
	if t.mouseMode == 0 {
		return nil
	}
	if motion {
		if t.mouseMode == 1000 {
			return nil
		}
		if t.mouseMode == 1002 && button == 0 {
			return nil
		}
	}
	if x < 1 {
		x = 1
	}
	if y < 1 {
		y = 1
	}
	mod := 0
	if mods&1 != 0 {
		mod += 4
	}
	if mods&2 != 0 {
		mod += 8
	}
	if mods&4 != 0 {
		mod += 16
	}
	code := 0
	release := false
	switch button {
	case 1, 2, 3:
		code = int(button) - 1
		if motion {
			code += 32
		}
		release = !press && !motion
	case 4:
		if !press {
			return nil
		}
		code = 64
	case 5:
		if !press {
			return nil
		}
		code = 65
	default:
		if motion {
			code = 35
		} else {
			return nil
		}
	}
	code += mod
	if t.mouseSGR {
		term := byte('M')
		if release {
			term = 'm'
		}
		buf := make([]byte, 0, 24)
		buf = append(buf, "\x1b[<"...)
		buf = strconv.AppendInt(buf, int64(code), 10)
		buf = append(buf, ';')
		buf = strconv.AppendInt(buf, int64(x), 10)
		buf = append(buf, ';')
		buf = strconv.AppendInt(buf, int64(y), 10)
		buf = append(buf, term)
		return buf
	}
	if release {
		code = 3 + mod
	}
	if code > 223 {
		code = 223
	}
	if x > 223 {
		x = 223
	}
	if y > 223 {
		y = 223
	}
	return []byte{0x1b, '[', 'M', byte(32 + code), byte(32 + x), byte(32 + y)}
}

// EncodeFocus returns the focus reporting sequence when mode 1004 is enabled.
func (t *Terminal) EncodeFocus(focused bool) []byte {
	if !t.focusReporting {
		return nil
	}
	if focused {
		return []byte("\x1b[I")
	}
	return []byte("\x1b[O")
}
