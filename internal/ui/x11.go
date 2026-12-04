package ui

import (
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/randr"
	"github.com/jezek/xgb/xproto"
)

// x11 talks to the X server directly for the few things Fyne does not expose:
// detecting that a window was minimized and placing the mini panel near the tray.
type x11 struct {
	conn       *xgb.Conn
	root       xproto.Window
	screenW    int
	screenH    int
	wmState    xproto.Atom
	netWmState xproto.Atom
	netHidden  xproto.Atom
	hasRandr   bool
}

func newX11() (*x11, error) {
	conn, err := xgb.NewConn()
	if err != nil {
		return nil, err
	}
	setup := xproto.Setup(conn)
	scr := setup.DefaultScreen(conn)
	x := &x11{conn: conn, root: scr.Root, screenW: int(scr.WidthInPixels), screenH: int(scr.HeightInPixels)}
	x.wmState = x.atom("WM_STATE")
	x.netWmState = x.atom("_NET_WM_STATE")
	x.netHidden = x.atom("_NET_WM_STATE_HIDDEN")
	x.hasRandr = randr.Init(conn) == nil
	return x, nil
}

func (x *x11) atom(name string) xproto.Atom {
	r, err := xproto.InternAtom(x.conn, false, uint16(len(name)), name).Reply()
	if err != nil {
		return 0
	}
	return r.Atom
}

// minimized reports whether the window manager iconified the window.
func (x *x11) minimized(win uint32) bool {
	if win == 0 {
		return false
	}
	if r, err := xproto.GetProperty(x.conn, false, xproto.Window(win), x.wmState, xproto.AtomAny, 0, 2).Reply(); err == nil && len(r.Value) >= 4 {
		if xgb.Get32(r.Value) == 3 { // IconicState
			return true
		}
	}
	if r, err := xproto.GetProperty(x.conn, false, xproto.Window(win), x.netWmState, xproto.AtomAtom, 0, 32).Reply(); err == nil {
		for i := 0; i+4 <= len(r.Value); i += 4 {
			if xproto.Atom(xgb.Get32(r.Value[i:])) == x.netHidden {
				return true
			}
		}
	}
	return false
}

// viewable reports whether the window is currently mapped on screen.
func (x *x11) viewable(win uint32) bool {
	if win == 0 {
		return false
	}
	r, err := xproto.GetWindowAttributes(x.conn, xproto.Window(win)).Reply()
	return err == nil && r.MapState == xproto.MapStateViewable
}

// primaryArea returns the geometry of the primary monitor (whole screen as fallback).
func (x *x11) primaryArea() (int, int, int, int) {
	if x.hasRandr {
		if p, err := randr.GetOutputPrimary(x.conn, x.root).Reply(); err == nil && p.Output != 0 {
			if info, err := randr.GetOutputInfo(x.conn, p.Output, 0).Reply(); err == nil && info.Crtc != 0 {
				if c, err := randr.GetCrtcInfo(x.conn, info.Crtc, 0).Reply(); err == nil && c.Width > 0 {
					return int(c.X), int(c.Y), int(c.Width), int(c.Height)
				}
			}
		}
	}
	return 0, 0, x.screenW, x.screenH
}

// moveTopRight places the window in the top right corner of the primary monitor, below the top bar.
func (x *x11) moveTopRight(win uint32, margin, top int) {
	if win == 0 {
		return
	}
	g, err := xproto.GetGeometry(x.conn, xproto.Drawable(win)).Reply()
	if err != nil {
		return
	}
	ax, ay, aw, _ := x.primaryArea()
	px := ax + aw - int(g.Width) - margin
	py := ay + top
	if px < ax {
		px = ax
	}
	xproto.ConfigureWindow(x.conn, xproto.Window(win), xproto.ConfigWindowX|xproto.ConfigWindowY, []uint32{uint32(px), uint32(py)})
	x.conn.Sync()
}
