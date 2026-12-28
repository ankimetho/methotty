package vt

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func graphics(s string) string { return "\x1b_G" + s + "\x1b\\" }

func inlinePNG(t *testing.T) string {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	im.SetNRGBA(0, 0, color.NRGBA{255, 0, 0, 255})
	im.SetNRGBA(1, 0, color.NRGBA{0, 255, 0, 128})
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestKittyChunkedPNG(t *testing.T) {
	term := NewTerminal(12, 4, 0)
	var reply string
	term.OnReply = func(b []byte) { reply += string(b) }
	payload := inlinePNG(t)
	for _, b := range []byte(graphics("a=T,t=d,i=55,p=2,f=100,c=3,r=2,m=1;"+payload[:12]) + "AB" + graphics("m=1;"+payload[12:])) {
		term.Write([]byte{b})
	}
	if len(term.Images()) != 0 || reply != "" {
		t.Fatal("published before final chunk")
	}
	term.Write([]byte(graphics("m=0;") + "!"))
	images := term.Images()
	if reply != graphics("i=55,p=2;OK") || len(images) != 1 {
		t.Fatalf("got %q, images=%v", reply, images)
	}
	im := images[0]
	if im.Col != 2 || im.Line != 0 || im.Cols != 3 || im.Rows != 2 || im.Pix.RGBAAt(1, 0) != (color.RGBA{0, 128, 0, 128}) {
		t.Fatalf("placement = %+v, pixels %v", im, im.Pix.Pix)
	}
	if term.VisibleLine(1)[5].Rune != '!' {
		t.Fatal("text not behind image")
	}
	checkCursorPosition(t, term, 6, 1)
}

func TestKittyTransmitPlaceDelete(t *testing.T) {
	term := NewTerminal(8, 3, 0)
	var reply string
	term.OnReply = func(b []byte) { reply = string(b) }
	send := func(s string) { term.Write([]byte(graphics(s))) }
	send("a=t,i=9,f=24,s=2,v=1;/wAAAP8A")
	if len(term.Images()) != 0 || term.imageBytes != 8 || reply != graphics("i=9;OK") {
		t.Fatal("bad transmit", reply)
	}
	send("a=p,i=9,p=1,C=1")
	send("a=p,i=9,p=2,C=1,x=1,w=1,z=-1")
	checkCursorPosition(t, term, 0, 0)
	ims := term.Images()
	if len(ims) != 2 || ims[0].ID == ims[1].ID || ims[0].Pix.RGBAAt(0, 0).G != 255 || ims[1].Pix.RGBAAt(0, 0).R != 255 || term.imageBytes != 8 {
		t.Fatalf("bad placements: %+v cost=%d", ims, term.imageBytes)
	}
	term.Write([]byte("\x1b[2;4H"))
	send("a=p,i=9,p=1,C=1")
	if ims = term.Images(); len(ims) != 2 || ims[1].Col != 3 || ims[1].Line != 1 {
		t.Fatal("placement id not replaced", ims)
	}
	send("a=d,d=I,i=9,p=1")
	if len(term.Images()) != 1 || term.imageBytes != 8 {
		t.Fatal("other placement lost")
	}
	send("a=d,d=i,i=9")
	if len(term.Images()) != 0 || term.imageBytes != 8 {
		t.Fatal("lowercase delete discarded pixels")
	}
	send("a=p,i=9")
	if len(term.Images()) != 1 {
		t.Fatal("redisplay failed", reply)
	}
	send("a=d,d=I,i=9")
	send("a=p,i=9")
	if len(term.Images()) != 0 || term.imageBytes != 0 || !strings.Contains(reply, "ENOENT") {
		t.Fatal("image not freed", reply)
	}
}

func TestKittyQueryQuietAndReplace(t *testing.T) {
	term := NewTerminal(8, 3, 0)
	var reply string
	term.OnReply = func(b []byte) { reply += string(b) }
	term.Write([]byte(graphics("a=T,i=31,s=1,v=1,q=1;/wAAgA==") + graphics("i=31,s=1,v=1,a=q,t=d,f=24;AAAA") + "\x1b[c"))
	if reply != graphics("i=31;OK")+deviceAttributes {
		t.Fatalf("query reply %q", reply)
	}
	if ims := term.Images(); len(ims) != 1 || ims[0].Pix.RGBAAt(0, 0) != (color.RGBA{128, 0, 0, 128}) {
		t.Fatal("query changed image", ims)
	}
	checkCursorPosition(t, term, 1, 0)
	reply = ""
	term.Write([]byte(graphics("a=p,i=404,q=2") + graphics("a=q,i=31,q=1,f=100;AAAA")))
	if reply != graphics("i=31;"+kittyInvalid) {
		t.Fatalf("quiet reply: %q", reply)
	}
	term.Write([]byte(graphics("i=31,s=1,v=1;/////w==")))
	if len(term.Images()) != 0 || term.imageBytes != 4 {
		t.Fatal("retransmission kept old placements")
	}
}

func TestKittyRejectAndRecover(t *testing.T) {
	term := NewTerminal(10, 3, 0)
	var reply string
	term.OnReply = func(b []byte) { reply += string(b) }
	for _, cmd := range []string{
		"t=f,s=1,v=1,f=24;AAAA", "t=t,s=1,v=1,f=24;AAAA", "t=s,s=1,v=1,f=24;AAAA",
		"f=100;AAAA", "s=1,v=1;AAAA", "f=24,s=1,v=1;AAAAAA==", "s=1,v=1;*&!@",
		"s=4294967295,v=1;AAAA", "f=24,s=5001,v=5000;AAAA", "s=0,v=1;AAAA",
		"s=1,v=1,f=24,c=99999;AAAA", "s=1,v=1,f=24,c=1500,r=800;AAAA",
		"f=24,s=1,v=1;" + strings.Repeat("A", maxKittyAPC+100),
	} {
		reply = ""
		term.Write([]byte(graphics("a=T,i=1," + cmd)))
		if !strings.HasPrefix(reply, "\x1b_Gi=1;E") || len(term.Images()) != 0 || term.kitty.pending != nil {
			t.Fatalf("accepted %.80s: %q", cmd, reply)
		}
	}
	checkCursorPosition(t, term, 0, 0)
	term.Write([]byte(graphics("a=T,i=4,s=1,v=1,m=1;/wAA") + "\x1b_Gm=0;\x18" + graphics("m=0;gA==") + "\x1b_non-graphics\x1b\\OK"))
	if len(term.Images()) != 0 || term.kitty.pending != nil || term.VisibleLine(0)[0].Rune != 'O' {
		t.Fatal("parser recovery failed")
	}
}

func TestKittyCompressedAndScreenIsolation(t *testing.T) {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	w.Write([]byte{1, 2, 3, 4, 5, 6})
	w.Close()
	data := base64.StdEncoding.EncodeToString(buf.Bytes())
	term := NewTerminal(8, 3, 0)
	term.Write([]byte(graphics("a=T,i=2,f=24,o=z,s=1,v=1;" + data)))
	if len(term.Images()) != 0 {
		t.Fatal("accepted excess decompressed data")
	}
	term.Write([]byte(graphics("a=T,i=2,f=24,o=z,s=2,v=1;" + data)))
	if ims := term.Images(); len(ims) != 1 || ims[0].Pix.RGBAAt(1, 0).B != 6 {
		t.Fatal(ims)
	}
	term.Write([]byte("\x1b[?1049h" + graphics("a=p,i=2")))
	if len(term.Images()) != 0 {
		t.Fatal("main image visible on alternate")
	}
	term.Write([]byte(graphics("a=T,i=2,f=24,s=1,v=1;AAAA") + "\x1b[?1049l"))
	if len(term.Images()) != 1 || term.imageBytes != 8 {
		t.Fatal("alternate store leaked or replaced main")
	}
	term.Write([]byte("\x1bc" + graphics("a=p,i=2")))
	if len(term.Images()) != 0 || term.imageBytes != 0 {
		t.Fatal("reset retained image")
	}
}

func TestKittyNumberAndFailedReplacement(t *testing.T) {
	term := NewTerminal(8, 3, 0)
	var reply string
	term.OnReply = func(b []byte) { reply = string(b) }
	term.Write([]byte(graphics("a=T,I=42,f=24,s=1,v=1;AAAA")))
	if reply != graphics("i=1,I=42;OK") || len(term.Images()) != 1 {
		t.Fatal("no assigned ID", reply)
	}
	term.Write([]byte(graphics("a=T,i=1,f=24,s=1,v=1,x=3;////")))
	if reply != graphics("i=1;"+kittyInvalid) || len(term.Images()) != 1 {
		t.Fatal("invalid crop replaced original", reply)
	}
	term.Write([]byte(graphics("a=p,I=42")))
	if ims := term.Images(); len(ims) != 2 || ims[1].Pix.RGBAAt(0, 0).R != 0 {
		t.Fatal("lost original pixels", ims)
	}
	term.Write([]byte(graphics("a=d,d=N,I=42")))
	if len(term.Images()) != 0 || term.imageBytes != 0 {
		t.Fatal("numbered image not deleted")
	}
}

func TestKittyInterruptedTransfer(t *testing.T) {
	for _, interrupt := range []string{"\x1b[?1049h", "\x1bc", "\x1b_Gm=0;\x1b\x1b[H", graphics("a=d")} {
		term := NewTerminal(4, 2, 0)
		term.Write([]byte(graphics("a=T,i=2,s=1,v=1,m=1;/wAA") + interrupt + graphics("m=0;gA==") + "A"))
		if len(term.Images()) != 0 || term.kitty.pending != nil || term.VisibleLine(0)[0].Rune != 'A' {
			t.Fatalf("transfer survived %q", interrupt)
		}
	}
}

func TestKittyLimitsAndDeleteAll(t *testing.T) {
	term := NewTerminal(4, 2, 0)
	for i := 1; i <= maxImageCount+1; i++ {
		term.Write([]byte(graphics(fmt.Sprintf("a=t,i=%d,f=24,s=1,v=1;AAAA", i))))
	}
	if term.findKitty(kittyCommand{id: 1}) != nil || len(term.kitty.images) != maxImageCount || term.imageBytes != maxImageCount*4 {
		t.Fatal("named cache not bounded")
	}
	// Large display rectangles account for renderer allocations without
	// actually allocating the scaled images in the VT.
	for range 5 {
		term.Write([]byte(graphics("a=p,i=2,c=500,r=250,C=1")))
	}
	if len(term.Images()) != 2 || term.imageBytes > maxImageBytes {
		t.Fatal("scaled placement costs not bounded", term.imageBytes)
	}
	term.Write([]byte(graphics("a=d,d=A")))
	if len(term.Images()) != 0 || term.imageBytes != 0 {
		t.Fatal("delete all retained pixels")
	}
}
