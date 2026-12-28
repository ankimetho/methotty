package vt

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"image"
	"image/png"
	"io"
	"strconv"
	"strings"
)

// Kitty direct transmission only. No filesystem, temporary-file or shared
// memory operations, including for capability probes.
const (
	maxKittyHeader   = 1024
	maxKittyChunk    = 4096
	maxKittyAPC      = 1 + maxKittyHeader + 1 + maxKittyChunk // G<header>;<base64>
	kittyInvalid     = "EINVAL:Invalid graphics data"
	kittyTooLarge    = "EFBIG:Image too large"
	kittyUnsupported = "ENOTSUP:Unsupported graphics option"
)

type kittyState struct {
	pending *kittyTransfer
	images  []*kittyImage // named images, oldest first
	nextID  uint32
}

type kittyTransfer struct {
	cmd  kittyCommand
	data []byte
}

type kittyCommand struct {
	action, del                 byte
	id, number, pid             uint32
	quiet                       int
	more, noMove, compressed    bool
	format, width, height, size int
	cols, rows                  int
	x, y, w, h                  int
	z                           int32
}

func (c kittyCommand) reply(t *Terminal, status string) {
	if c.id == 0 && c.number == 0 || c.quiet == 2 || c.quiet == 1 && status == "OK" {
		return
	}
	// Only echo parsed integers, never untrusted control data or decoder errors.
	s := "\x1b_Gi=" + strconv.FormatUint(uint64(c.id), 10)
	if c.number != 0 {
		s += ",I=" + strconv.FormatUint(uint64(c.number), 10)
	}
	if c.pid != 0 {
		s += ",p=" + strconv.FormatUint(uint64(c.pid), 10)
	}
	t.reply(s + ";" + status + "\x1b\\")
}

// Parse the entire header even on error so i and q are honored regardless of
// key order. Continuations contain only m and, optionally, q.
func parseKitty(header string) (c kittyCommand, continuation bool, failure string) {
	c.action, c.del, c.format = 't', 'a', 32
	continuation = true
	var seen [256]bool
	for field := range strings.SplitSeq(header, ",") {
		if field == "" {
			continue
		}
		if len(field) < 3 || field[1] != '=' || seen[field[0]] {
			failure = kittyInvalid
			continue
		}
		k, value := field[0], field[2:]
		seen[k] = true
		if k != 'm' && k != 'q' {
			continuation = false
		}
		switch k {
		case 'a', 'd', 't', 'o':
			if len(value) != 1 {
				failure = kittyInvalid
				continue
			}
			switch k {
			case 'a':
				c.action = value[0]
			case 'd':
				c.del = value[0]
			case 't':
				if value != "d" {
					failure = kittyUnsupported
				}
			case 'o':
				c.compressed = value == "z"
				if !c.compressed {
					failure = kittyUnsupported
				}
			}
			continue
		case 'z':
			n, err := strconv.ParseInt(value, 10, 32)
			if err != nil {
				failure = kittyInvalid
			}
			c.z = int32(n)
			continue
		}
		n, err := strconv.ParseUint(value, 10, 32)
		if err != nil {
			failure = kittyInvalid
			continue
		}
		switch k {
		case 'i':
			c.id = uint32(n)
		case 'I':
			c.number = uint32(n)
		case 'p':
			c.pid = uint32(n)
		case 'q':
			if n > 2 {
				failure = kittyInvalid
			} else {
				c.quiet = int(n)
			}
		case 'm', 'C':
			if n > 1 {
				failure = kittyInvalid
			}
			if k == 'm' {
				c.more = n == 1
			} else {
				c.noMove = n == 1
			}
		case 'S':
			if n > maxImageString {
				failure = kittyTooLarge
			}
			c.size = int(n)
		case 'N': // optional usage hints
		case 'X', 'Y', 'U', 'O', 'P', 'Q':
			if n != 0 {
				failure = kittyUnsupported
			}
		default:
			if n > maxImageSide {
				failure = kittyTooLarge
				continue
			}
			switch k {
			case 's':
				c.width = int(n)
			case 'v':
				c.height = int(n)
			case 'f':
				c.format = int(n)
			case 'c':
				c.cols = int(n)
			case 'r':
				c.rows = int(n)
			case 'x':
				c.x = int(n)
			case 'y':
				c.y = int(n)
			case 'w':
				c.w = int(n)
			case 'h':
				c.h = int(n)
			default:
				failure = kittyUnsupported
			}
		}
	}
	if c.id != 0 && c.number != 0 {
		failure = kittyInvalid
	}
	return
}

func (t *Terminal) kittyGraphics(data []byte, overflow bool) {
	pending := t.kitty.pending
	t.kitty.pending = nil
	if data == nil { // CAN, SUB or interrupted APC
		return
	}
	header, payload, _ := bytes.Cut(data, []byte{';'})
	if len(header) > maxKittyHeader {
		return
	}
	c, continuation, failure := parseKitty(string(header))
	var encoded []byte
	if pending != nil && continuation {
		more, quiet := c.more, c.quiet
		c, encoded = pending.cmd, pending.data
		c.more, c.quiet = more, max(c.quiet, quiet)
	}
	if overflow || len(payload) > maxKittyChunk || len(payload) > maxImageString-len(encoded) {
		failure = kittyTooLarge
	}
	if failure != "" {
		c.reply(t, failure)
		return
	}
	switch c.action {
	case 'd':
		t.deleteKitty(c)
		return
	case 'p':
		k := t.findKitty(c)
		if k == nil {
			c.reply(t, "ENOENT:Image not found")
			return
		}
		c.id = k.id
		t.commitKitty(c, k)
		return
	case 't', 'T', 'q':
		if c.format != 100 && c.format != 24 && c.format != 32 {
			c.reply(t, kittyUnsupported)
			return
		}
		if c.format != 100 {
			if !validImageSize(c.width, c.height) {
				c.reply(t, kittyInvalid)
				return
			}
			c.size = c.width * c.height * (c.format / 8)
			if !c.compressed && len(encoded)+len(payload) > base64.StdEncoding.EncodedLen(c.size) {
				c.reply(t, kittyInvalid)
				return
			}
		}
	default:
		c.reply(t, kittyUnsupported)
		return
	}
	// One transfer at a time. The first chunk owns the metadata; the final
	// chunk determines the cursor position. Do not publish partial images.
	encoded = append(encoded, payload...)
	if c.more {
		t.kitty.pending = &kittyTransfer{cmd: c, data: encoded}
		return
	}
	t.decodeImage(func() imageResult {
		pix, failure := decodeKitty(c, encoded)
		return func(t *Terminal) {
			if failure != "" {
				c.reply(t, failure)
			} else if c.action == 'q' {
				c.reply(t, "OK")
			} else {
				t.commitKitty(c, &kittyImage{id: c.id, number: c.number, alt: t.active == t.alt, pix: pix})
			}
		}
	})
}

func decodeKitty(c kittyCommand, encoded []byte) (*image.RGBA, string) {
	// The assembled input is owned by this job. Decode in place.
	enc := base64.StdEncoding
	if len(encoded)%4 != 0 {
		enc = base64.RawStdEncoding
	}
	n, err := enc.Decode(encoded, encoded)
	if err != nil || n == 0 {
		return nil, kittyInvalid
	}
	data := encoded[:n]
	expected := c.size
	if c.compressed {
		if expected == 0 { // PNG with o=z requires S
			return nil, kittyInvalid
		}
		r, err := zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, kittyInvalid
		}
		defer r.Close()
		data, err = io.ReadAll(io.LimitReader(r, int64(expected)+1))
		if err != nil || len(data) != expected {
			return nil, kittyInvalid
		}
	}
	if c.format == 100 {
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, kittyInvalid
		}
		if !validImageSize(cfg.Width, cfg.Height) {
			return nil, kittyTooLarge
		}
		src, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, kittyInvalid
		}
		return toRGBA(src, cfg.Width, cfg.Height), ""
	}
	if len(data) != expected {
		return nil, kittyInvalid
	}
	bounds := image.Rect(0, 0, c.width, c.height)
	if c.format == 32 {
		// Kitty sends straight alpha; the renderer needs premultiplied RGBA.
		src := &image.NRGBA{Pix: data, Stride: 4 * c.width, Rect: bounds}
		return toRGBA(src, c.width, c.height), ""
	}
	img := image.NewRGBA(bounds)
	for i, j := 0, 0; i < len(data); i, j = i+3, j+4 {
		img.Pix[j], img.Pix[j+1], img.Pix[j+2], img.Pix[j+3] = data[i], data[i+1], data[i+2], 255
	}
	return img, ""
}
