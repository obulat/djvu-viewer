package ocr

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"runtime"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

func init() {
	// Before Tesseract: it comes with the system, and reads print well.
	engines = append([]func() Engine{func() Engine {
		if err := loadVision(); err != nil {
			return nil
		}
		return &Vision{}
	}}, engines...)
}

var (
	visionOnce sync.Once
	visionErr  error
)

// loadVision loads the frameworks Vision needs, through the Objective-C
// runtime, without cgo.
func loadVision() error {
	visionOnce.Do(func() {
		for _, f := range []string{
			"/System/Library/Frameworks/Foundation.framework/Foundation",
			"/System/Library/Frameworks/Vision.framework/Vision",
		} {
			if _, err := purego.Dlopen(f, purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
				visionErr = fmt.Errorf("ocr: %s: %w", f, err)
				return
			}
		}
		if objc.GetClass("VNRecognizeTextRequest") == 0 {
			visionErr = errors.New("ocr: Vision has no text recognition here")
		}
	})
	return visionErr
}

// Vision is macOS's own text recognition.
type Vision struct {
	once  sync.Once
	codes map[string]string // Vision's code, as "ru-RU", by tag
	langs []Language
	err   error
}

func (v *Vision) Name() string { return "Apple Vision" }

type cgRect struct{ X, Y, W, H float64 }

type nsRange struct{ Location, Length uint }

func sel(name string) objc.SEL { return objc.RegisterName(name) }

func nsString(s string) objc.ID {
	b := append([]byte(s), 0)
	return objc.ID(objc.GetClass("NSString")).Send(sel("stringWithUTF8String:"), unsafe.Pointer(&b[0]))
}

func goString(ns objc.ID) string {
	if ns == 0 {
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

func nsArray(ids []objc.ID) objc.ID {
	if len(ids) == 0 {
		return objc.ID(objc.GetClass("NSArray")).Send(sel("array"))
	}
	return objc.ID(objc.GetClass("NSArray")).Send(sel("arrayWithObjects:count:"), unsafe.Pointer(&ids[0]), uint(len(ids)))
}

func count(arr objc.ID) int { return int(objc.Send[uint](arr, sel("count"))) }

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

func newRequest() objc.ID {
	req := objc.ID(objc.GetClass("VNRecognizeTextRequest")).Send(sel("alloc")).Send(sel("init"))
	req.Send(sel("setRecognitionLevel:"), 0) // accurate
	req.Send(sel("setUsesLanguageCorrection:"), true)
	return req
}

func (v *Vision) load() {
	if v.err = loadVision(); v.err != nil {
		return
	}
	withPool(func() {
		req := newRequest()
		defer req.Send(sel("release"))
		var nserr objc.ID
		codes := req.Send(sel("supportedRecognitionLanguagesAndReturnError:"), unsafe.Pointer(&nserr))
		if codes == 0 {
			v.err = errors.New("ocr: Vision lists no languages")
			return
		}
		v.codes = map[string]string{}
		for i := range count(codes) {
			code := goString(item(codes, i))
			tag := base(code)
			if _, ok := v.codes[tag]; !ok {
				v.codes[tag] = code
				v.langs = append(v.langs, NewLanguage(tag))
			}
		}
		v.langs = sortLanguages(v.langs)
	})
}

func (v *Vision) Languages() ([]Language, error) {
	v.once.Do(v.load)
	return v.langs, v.err
}

func (v *Vision) Recognize(img image.Image, tags []string) ([]Word, error) {
	v.once.Do(v.load)
	if v.err != nil {
		return nil, v.err
	}
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		return nil, err
	}
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	var words []Word
	var rerr error
	withPool(func() {
		raw := data.Bytes()
		nsdata := objc.ID(objc.GetClass("NSData")).Send(sel("dataWithBytes:length:"), unsafe.Pointer(&raw[0]), uint(len(raw)))
		opts := objc.ID(objc.GetClass("NSDictionary")).Send(sel("dictionary"))
		handler := objc.ID(objc.GetClass("VNImageRequestHandler")).Send(sel("alloc")).Send(sel("initWithData:options:"), nsdata, opts)
		defer handler.Send(sel("release"))
		req := newRequest()
		defer req.Send(sel("release"))
		var codes []objc.ID
		for _, t := range tags {
			if c, ok := v.codes[base(t)]; ok {
				codes = append(codes, nsString(c))
			}
		}
		if len(codes) > 0 {
			req.Send(sel("setRecognitionLanguages:"), nsArray(codes))
		} else {
			req.Send(sel("setAutomaticallyDetectsLanguage:"), true)
		}
		var nserr objc.ID
		if !objc.Send[bool](handler, sel("performRequests:error:"), nsArray([]objc.ID{req}), unsafe.Pointer(&nserr)) {
			if nserr == 0 {
				// No reason given: its services are out of reach.
				rerr = fmt.Errorf("%w: Vision failed without an error", ErrUnavailable)
				return
			}
			rerr = fmt.Errorf("ocr: Vision: %s", goString(nserr.Send(sel("localizedDescription"))))
			return
		}
		results := req.Send(sel("results"))
		for i := range count(results) {
			obs := item(results, i)
			cand := obs.Send(sel("topCandidates:"), uint(1)).Send(sel("firstObject"))
			if cand == 0 {
				continue
			}
			line := goString(cand.Send(sel("string")))
			// The words, by their ranges in UTF-16, as NSString counts.
			pos := 0
			for _, word := range strings.Fields(line) {
				at := strings.Index(line[pos:], word) + pos
				loc := len(utf16.Encode([]rune(line[:at])))
				n := len(utf16.Encode([]rune(word)))
				pos = at + len(word)
				var boxErr objc.ID
				rect := cand.Send(sel("boundingBoxForRange:error:"), nsRange{uint(loc), uint(n)}, unsafe.Pointer(&boxErr))
				if rect == 0 {
					continue
				}
				r := objc.Send[cgRect](rect, sel("boundingBox"))
				// Vision's boxes are fractions of the image, from its
				// bottom left.
				box := image.Rect(int(r.X*w), int((1-r.Y-r.H)*h), int((r.X+r.W)*w+0.5), int((1-r.Y)*h+0.5))
				if utf8.RuneCountInString(word) > 0 && !box.Empty() {
					words = append(words, Word{Text: word, Box: box.Add(b.Min), Line: i})
				}
			}
		}
	})
	return words, rerr
}
