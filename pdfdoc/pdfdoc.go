// Package pdfdoc opens PDF books for the viewer, with the system's own
// PDF engine: pages, their words with boxes, the outline, links and the
// metadata, in the terms of package go-djvu, so that the viewer shows them
// as it does DjVu pages.
//
// Page pixels are those of the page printed at DPI dots per inch, as a
// scan's, turned as the page says it is shown.
package pdfdoc

import "errors"

// DPI is the resolution pages are measured in: as fine as most scans, so
// that zooming in renders sharper, the vector drawing allowing it.
const DPI = 300

// ErrUnsupported is returned where the system has no PDF engine.
var ErrUnsupported = errors.New("pdfdoc: PDF is not supported on this system")
