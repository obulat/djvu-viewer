//go:build darwin

package pdfdoc

import (
	"errors"
	"fmt"
	"image"
	"math"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"
	"unsafe"

	"djvu-viewer/godjvu"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type cgRect struct{ X, Y, W, H float64 }

var (
	loadOnce sync.Once
	loadErr  error

	cfURLCreateFromFileSystemRepresentation func(alloc uintptr, buf *byte, n int, isDir bool) uintptr
	cfRelease                               func(uintptr)

	cgPDFDocumentCreateWithURL       func(url uintptr) uintptr
	cgPDFDocumentRelease             func(uintptr)
	cgPDFDocumentIsUnlocked          func(uintptr) bool
	cgPDFDocumentGetNumberOfPages    func(uintptr) uint
	cgPDFDocumentGetPage             func(doc uintptr, n uint) uintptr
	cgPDFPageGetBoxRect              func(page uintptr, box int32) cgRect
	cgPDFPageGetRotationAngle        func(page uintptr) int32
	cgColorSpaceCreateDeviceRGB      func() uintptr
	cgColorSpaceRelease              func(uintptr)
	cgBitmapContextCreate            func(data unsafe.Pointer, w, h, bpc, bpr uint, cs uintptr, info uint32) uintptr
	cgContextRelease                 func(uintptr)
	cgContextSetRGBFillColor         func(ctx uintptr, r, g, b, a float64)
	cgContextFillRect                func(ctx uintptr, r cgRect)
	cgContextScaleCTM                func(ctx uintptr, sx, sy float64)
	cgContextTranslateCTM            func(ctx uintptr, tx, ty float64)
	cgContextRotateCTM               func(ctx uintptr, angle float64)
	cgContextClipToRect              func(ctx uintptr, r cgRect)
	cgContextDrawPDFPage             func(ctx uintptr, page uintptr)
	cgContextSetInterpolationQuality func(ctx uintptr, q int32)
)

const (
	cropBox = 1 // kCGPDFCropBox
	// kCGImageAlphaPremultipliedLast, bytes in order: R, G, B, A as
	// image.RGBA has them.
	rgbaLast    = 1
	highQuality = 3 // kCGInterpolationHigh
)

// load binds CoreGraphics and PDFKit through the C and Objective-C
// runtimes, without cgo.
func load() error {
	loadOnce.Do(func() {
		libs := map[string]uintptr{}
		for _, f := range []string{
			"/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation",
			"/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics",
			"/System/Library/Frameworks/Foundation.framework/Foundation",
			"/System/Library/Frameworks/PDFKit.framework/PDFKit",
		} {
			h, err := purego.Dlopen(f, purego.RTLD_GLOBAL|purego.RTLD_NOW)
			if err != nil {
				loadErr = fmt.Errorf("pdfdoc: %s: %w", f, err)
				return
			}
			libs[f[strings.LastIndex(f, "/")+1:]] = h
		}
		cf, cg := libs["CoreFoundation"], libs["CoreGraphics"]
		purego.RegisterLibFunc(&cfURLCreateFromFileSystemRepresentation, cf, "CFURLCreateFromFileSystemRepresentation")
		purego.RegisterLibFunc(&cfRelease, cf, "CFRelease")
		for name, fn := range map[string]any{
			"CGPDFDocumentCreateWithURL":       &cgPDFDocumentCreateWithURL,
			"CGPDFDocumentRelease":             &cgPDFDocumentRelease,
			"CGPDFDocumentIsUnlocked":          &cgPDFDocumentIsUnlocked,
			"CGPDFDocumentGetNumberOfPages":    &cgPDFDocumentGetNumberOfPages,
			"CGPDFDocumentGetPage":             &cgPDFDocumentGetPage,
			"CGPDFPageGetBoxRect":              &cgPDFPageGetBoxRect,
			"CGPDFPageGetRotationAngle":        &cgPDFPageGetRotationAngle,
			"CGColorSpaceCreateDeviceRGB":      &cgColorSpaceCreateDeviceRGB,
			"CGColorSpaceRelease":              &cgColorSpaceRelease,
			"CGBitmapContextCreate":            &cgBitmapContextCreate,
			"CGContextRelease":                 &cgContextRelease,
			"CGContextSetRGBFillColor":         &cgContextSetRGBFillColor,
			"CGContextFillRect":                &cgContextFillRect,
			"CGContextScaleCTM":                &cgContextScaleCTM,
			"CGContextTranslateCTM":            &cgContextTranslateCTM,
			"CGContextRotateCTM":               &cgContextRotateCTM,
			"CGContextClipToRect":              &cgContextClipToRect,
			"CGContextDrawPDFPage":             &cgContextDrawPDFPage,
			"CGContextSetInterpolationQuality": &cgContextSetInterpolationQuality,
		} {
			purego.RegisterLibFunc(fn, cg, name)
		}
		if objc.GetClass("PDFDocument") == 0 {
			loadErr = errors.New("pdfdoc: PDFKit is missing")
		}
	})
	return loadErr
}

// geometry is how a page's PDF space maps to its pixels: its crop box,
// its turn clockwise, and its size shown, in points.
type geometry struct {
	crop     cgRect
	rotation int
	w, h     float64
}

const pointsPerInch = 72

// pixels is the page's size in pixels.
func (g geometry) pixels() (int, int) {
	k := float64(DPI) / pointsPerInch
	return max(1, int(math.Round(g.w*k))), max(1, int(math.Round(g.h*k)))
}

// shown maps a point of PDF space to the page shown, in points, with y
// up.
func (g geometry) shown(x, y float64) (float64, float64) {
	x, y = x-g.crop.X, y-g.crop.Y
	cw, ch := g.crop.W, g.crop.H
	switch g.rotation {
	case 90:
		return y, cw - x
	case 180:
		return cw - x, ch - y
	case 270:
		return ch - y, x
	}
	return x, y
}

// box maps a rectangle of PDF space to the page's pixels, rows from the
// top.
func (g geometry) box(r cgRect) image.Rectangle {
	k := float64(DPI) / pointsPerInch
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, c := range [][2]float64{{r.X, r.Y}, {r.X + r.W, r.Y}, {r.X, r.Y + r.H}, {r.X + r.W, r.Y + r.H}} {
		u, v := g.shown(c[0], c[1])
		px, py := u*k, (g.h-v)*k
		minX, maxX = min(minX, px), max(maxX, px)
		minY, maxY = min(minY, py), max(maxY, py)
	}
	return image.Rect(int(math.Floor(minX)), int(math.Floor(minY)), int(math.Ceil(maxX)), int(math.Ceil(maxY)))
}

// Document is a PDF book. It is safe from any goroutine: one call at a
// time works on the document.
type Document struct {
	mu    sync.Mutex
	cg    uintptr
	kit   objc.ID
	pages []geometry
}

// Open opens the PDF at path.
func Open(path string) (*Document, error) {
	if err := load(); err != nil {
		return nil, err
	}
	p := []byte(path)
	url := cfURLCreateFromFileSystemRepresentation(0, &p[0], len(p), false)
	if url == 0 {
		return nil, fmt.Errorf("pdfdoc: %s: bad path", path)
	}
	defer cfRelease(url)
	cg := cgPDFDocumentCreateWithURL(url)
	if cg == 0 {
		return nil, fmt.Errorf("pdfdoc: %s is not a PDF the system can read", path)
	}
	if !cgPDFDocumentIsUnlocked(cg) {
		cgPDFDocumentRelease(cg)
		return nil, fmt.Errorf("pdfdoc: %s is protected by a password", path)
	}
	d := &Document{cg: cg}
	n := int(cgPDFDocumentGetNumberOfPages(cg))
	d.pages = make([]geometry, n)
	for i := range n {
		page := cgPDFDocumentGetPage(cg, uint(i+1))
		crop := cgPDFPageGetBoxRect(page, cropBox)
		rot := ((int(cgPDFPageGetRotationAngle(page)) % 360) + 360) % 360
		g := geometry{crop: crop, rotation: rot, w: crop.W, h: crop.H}
		if rot == 90 || rot == 270 {
			g.w, g.h = crop.H, crop.W
		}
		d.pages[i] = g
	}
	withPool(func() {
		nsurl := objc.ID(objc.GetClass("NSURL")).Send(sel("fileURLWithPath:"), nsString(path))
		d.kit = objc.ID(objc.GetClass("PDFDocument")).Send(sel("alloc")).Send(sel("initWithURL:"), nsurl)
	})
	return d, nil
}

// Close releases the document.
func (d *Document) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cg != 0 {
		cgPDFDocumentRelease(d.cg)
		d.cg = 0
	}
	if d.kit != 0 {
		withPool(func() { d.kit.Send(sel("release")) })
		d.kit = 0
	}
}

func (d *Document) PageCount() int { return len(d.pages) }

func (d *Document) geometry(i int) (geometry, error) {
	if i < 0 || i >= len(d.pages) {
		return geometry{}, fmt.Errorf("pdfdoc: page %d out of range [0, %d)", i, len(d.pages))
	}
	return d.pages[i], nil
}

// PageInfo returns page i's size in pixels at DPI.
func (d *Document) PageInfo(i int) (godjvu.PageInfo, error) {
	g, err := d.geometry(i)
	if err != nil {
		return godjvu.PageInfo{}, err
	}
	w, h := g.pixels()
	return godjvu.PageInfo{Width: w, Height: h, DPI: DPI}, nil
}

// Render draws page i to w×h pixels, on white.
func (d *Document) Render(i, w, h int) (*image.RGBA, error) {
	g, err := d.geometry(i)
	if err != nil {
		return nil, err
	}
	if w <= 0 || h <= 0 || w*h > godjvu.MaxRenderPixels {
		return nil, fmt.Errorf("pdfdoc: bad render size %dx%d", w, h)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cg == 0 {
		return nil, errors.New("pdfdoc: document closed")
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	cs := cgColorSpaceCreateDeviceRGB()
	defer cgColorSpaceRelease(cs)
	ctx := cgBitmapContextCreate(unsafe.Pointer(&img.Pix[0]), uint(w), uint(h), 8, uint(img.Stride), cs, rgbaLast)
	if ctx == 0 {
		return nil, errors.New("pdfdoc: no bitmap context")
	}
	defer cgContextRelease(ctx)
	cgContextSetRGBFillColor(ctx, 1, 1, 1, 1)
	cgContextFillRect(ctx, cgRect{0, 0, float64(w), float64(h)})
	cgContextSetInterpolationQuality(ctx, highQuality)
	// From the page's space to the bitmap's: what is last applies first.
	cgContextScaleCTM(ctx, float64(w)/g.w, float64(h)/g.h)
	cw, ch := g.crop.W, g.crop.H
	switch g.rotation {
	case 90:
		cgContextTranslateCTM(ctx, 0, cw)
		cgContextRotateCTM(ctx, -math.Pi/2)
	case 180:
		cgContextTranslateCTM(ctx, cw, ch)
		cgContextRotateCTM(ctx, math.Pi)
	case 270:
		cgContextTranslateCTM(ctx, ch, 0)
		cgContextRotateCTM(ctx, math.Pi/2)
	}
	cgContextTranslateCTM(ctx, -g.crop.X, -g.crop.Y)
	cgContextClipToRect(ctx, g.crop)
	cgContextDrawPDFPage(ctx, cgPDFDocumentGetPage(d.cg, uint(i+1)))
	runtime.KeepAlive(img)
	return img, nil
}

// Words returns page i's words in the order the page's text has them,
// with their boxes in the page's pixels.
func (d *Document) Words(i int) ([]godjvu.Word, error) {
	g, err := d.geometry(i)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.kit == 0 {
		return nil, nil
	}
	var words []godjvu.Word
	withPool(func() {
		page := d.kit.Send(sel("pageAtIndex:"), uint(i))
		if page == 0 {
			return
		}
		str := page.Send(sel("string"))
		if str == 0 {
			return
		}
		n := int(objc.Send[uint](str, sel("length")))
		if n == 0 {
			return
		}
		units := make([]uint16, n)
		str.Send(sel("getCharacters:range:"), unsafe.Pointer(&units[0]), nsRange{0, uint(n)})
		line, newLine := 0, false
		var lastBox image.Rectangle
		for at := 0; at < n; {
			r, size := decode(units[at:])
			if unicode.IsSpace(r) {
				if r == '\n' || r == '\r' || r == 0x2028 {
					newLine = true
				}
				at += size
				continue
			}
			from := at
			var box image.Rectangle
			for at < n {
				r, size := decode(units[at:])
				if unicode.IsSpace(r) {
					break
				}
				for k := range size {
					if b := objc.Send[cgRect](page, sel("characterBoundsAtIndex:"), int(at+k)); b.W > 0 || b.H > 0 {
						box = box.Union(g.box(b))
					}
				}
				at += size
			}
			if box.Empty() {
				continue
			}
			// A line ends at a line break, or where the text jumps to
			// another line without one, as a column's top.
			if len(words) > 0 && (newLine || box.Min.Y > lastBox.Max.Y || box.Max.Y < lastBox.Min.Y) {
				line++
			}
			newLine, lastBox = false, box
			words = append(words, godjvu.Word{Text: string(utf16.Decode(units[from:at])), Box: box, Line: line})
		}
	})
	return words, nil
}

func decode(u []uint16) (rune, int) {
	if len(u) >= 2 && utf16.IsSurrogate(rune(u[0])) {
		if r := utf16.DecodeRune(rune(u[0]), rune(u[1])); r != unicode.ReplacementChar {
			return r, 2
		}
	}
	return rune(u[0]), 1
}

// Outline returns the document's outline, its entries leading to pages
// as "#12" for page 12, or to web addresses.
func (d *Document) Outline() ([]*godjvu.Bookmark, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.kit == 0 {
		return nil, nil
	}
	var out []*godjvu.Bookmark
	withPool(func() {
		root := d.kit.Send(sel("outlineRoot"))
		if root != 0 {
			out = d.bookmarks(root, 0)
		}
	})
	return out, nil
}

func (d *Document) bookmarks(node objc.ID, depth int) []*godjvu.Bookmark {
	if depth > 64 {
		return nil
	}
	var out []*godjvu.Bookmark
	for k := range int(objc.Send[uint](node, sel("numberOfChildren"))) {
		child := node.Send(sel("childAtIndex:"), uint(k))
		b := &godjvu.Bookmark{Title: strings.TrimSpace(goString(child.Send(sel("label"))))}
		b.URL = d.target(child.Send(sel("destination")), child.Send(sel("action")))
		b.Children = d.bookmarks(child, depth+1)
		out = append(out, b)
	}
	return out
}

// target is where a destination or an action leads: "#12" for page 12, a
// web address, or "".
func (d *Document) target(dest, action objc.ID) string {
	if dest == 0 && action != 0 {
		if responds(action, "destination") {
			dest = action.Send(sel("destination"))
		} else if responds(action, "URL") {
			return goString(action.Send(sel("URL")).Send(sel("absoluteString")))
		}
	}
	if dest == 0 {
		return ""
	}
	page := dest.Send(sel("page"))
	if page == 0 {
		return ""
	}
	return "#" + strconv.Itoa(int(objc.Send[uint](d.kit, sel("indexForPage:"), page))+1)
}

func responds(o objc.ID, name string) bool {
	return objc.Send[bool](o, sel("respondsToSelector:"), sel(name))
}

// Links returns page i's links, their boxes in the page's pixels.
func (d *Document) Links(i int) ([]godjvu.Link, error) {
	g, err := d.geometry(i)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.kit == 0 {
		return nil, nil
	}
	var links []godjvu.Link
	withPool(func() {
		page := d.kit.Send(sel("pageAtIndex:"), uint(i))
		if page == 0 {
			return
		}
		anns := page.Send(sel("annotations"))
		for k := range count(anns) {
			a := item(anns, k)
			if goString(a.Send(sel("type"))) != "Link" {
				continue
			}
			url := ""
			if u := a.Send(sel("URL")); u != 0 {
				url = goString(u.Send(sel("absoluteString")))
			} else {
				url = d.target(a.Send(sel("destination")), a.Send(sel("action")))
			}
			if url == "" {
				continue
			}
			box := g.box(objc.Send[cgRect](a, sel("bounds")))
			links = append(links, godjvu.Link{URL: url, Shape: "rect", Box: box})
		}
	})
	return links, nil
}

// Metadata returns the document's information, its keys in lower case:
// "title", "author", "subject", "keywords", "creator", "producer".
func (d *Document) Metadata() (map[string]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	meta := map[string]string{}
	if d.kit == 0 {
		return meta, nil
	}
	withPool(func() {
		attrs := d.kit.Send(sel("documentAttributes"))
		if attrs == 0 {
			return
		}
		keys := attrs.Send(sel("allKeys"))
		for k := range count(keys) {
			key := item(keys, k)
			val := attrs.Send(sel("objectForKey:"), key)
			var s string
			switch {
			case responds(val, "UTF8String"):
				s = goString(val)
			case responds(val, "objectAtIndex:"):
				var parts []string
				for j := range count(val) {
					if e := item(val, j); responds(e, "UTF8String") {
						parts = append(parts, goString(e))
					}
				}
				s = strings.Join(parts, ", ")
			default:
				s = goString(val.Send(sel("description")))
			}
			if s = strings.TrimSpace(s); s != "" {
				meta[strings.ToLower(goString(key))] = s
			}
		}
	})
	return meta, nil
}

// PageOf returns the page a link leads to from page from: "#12" is page
// 12, counted from 1, "#+1" the next.
func (d *Document) PageOf(url string, from int) (int, bool) {
	ref, ok := strings.CutPrefix(url, "#")
	if !ok || ref == "" {
		return 0, false
	}
	n, err := strconv.Atoi(ref)
	if err != nil {
		return 0, false
	}
	page := n - 1
	if ref[0] == '+' || ref[0] == '-' {
		page = from + n
	}
	if page < 0 || page >= len(d.pages) {
		return 0, false
	}
	return page, true
}

type nsRange struct{ Location, Length uint }

func sel(name string) objc.SEL { return objc.RegisterName(name) }

func nsString(s string) objc.ID {
	b := append([]byte(s), 0)
	return objc.ID(objc.GetClass("NSString")).Send(sel("stringWithUTF8String:"), unsafe.Pointer(&b[0]))
}

func goString(ns objc.ID) string {
	if ns == 0 || !responds(ns, "UTF8String") {
		return ""
	}
	p := objc.Send[*byte](ns, sel("UTF8String"))
	if p == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}

func count(arr objc.ID) int {
	if arr == 0 {
		return 0
	}
	return int(objc.Send[uint](arr, sel("count")))
}

func item(arr objc.ID, i int) objc.ID { return arr.Send(sel("objectAtIndex:"), uint(i)) }

// withPool runs f on one thread, in an autorelease pool, as Foundation's
// objects need.
func withPool(f func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(sel("alloc")).Send(sel("init"))
	defer pool.Send(sel("drain"))
	f()
}
