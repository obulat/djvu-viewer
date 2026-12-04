# DjVu Viewer

[![CI](https://github.com/obulat/djvu-viewer/actions/workflows/ci.yml/badge.svg)](https://github.com/obulat/djvu-viewer/actions/workflows/ci.yml)

A fast, native reader for DjVu, PDF and EPUB books on macOS, written in Go without cgo. DjVu pages are drawn by [go-djvu](https://github.com/obulat/go-djvu), a pure-Go decoder that matches DjVuLibre pixel for pixel; PDFs by macOS's own engine; EPUBs are set as pages, one or two side by side.

![A 1909 DjVu scan of Studies in Lowland Scots, searched for "Scots", the hits highlighted on the page and listed in the sidebar](docs/screenshot.png)

![Pushkin's poem Winter Morning as an EPUB, set as two pages side by side, a stanza going on over the page](docs/epub.png)

## What it does

- **DjVu, PDF and EPUB** in tabs, the five shown last kept in memory, and restored when the app starts again.
- **Pages that scroll** one under another, one or two side by side, at fit page, fit width or any zoom, rendered at screen size: a 3400×4700 colour scan in about 70 ms.
- **Text**: select and copy it, search the whole book with hits highlighted, follow the table of contents and links.
- **OCR in any language** for scans without text, with Apple Vision or Tesseract, kept per book.
- **Save words** with their sentence, a translation and a note, and export them for Anki.
- **Edit a DjVu book's metadata and table of contents**, written back as DjVuLibre's tools read it.
- **Print booklets**: pages imposed two to a side, folded into signatures.
- **EPUB as a book**: chapters cut into pages that fit the window, paragraphs going on over the page between lines, or one column to scroll.

## Install

There is no signed release yet; build it with Go 1.27.4 or later on macOS:

```bash
git clone https://github.com/obulat/djvu-viewer
cd djvu-viewer
go tool mygo build -skip-dmg
ditto "build/darwin-arm64/DjVu Viewer.app" "/Applications/DjVu Viewer.app"
```

The app opens `.djvu`, `.djv`, `.pdf` and `.epub` files (`mygo.json` declares them): choose it in Finder's **Open With**, or make it the default with **Get Info ▸ Open with ▸ Change All…**. A book opened while the app runs opens in a tab of its own. To run it from the source instead:

```bash
go run . path/to/book.djvu
```

## How it was made

DjVu Viewer and go-djvu were written by Claude (Anthropic's Claude Code, with Claude Opus 5.5) in conversation with [Olga Bulat](https://github.com/obulat), who asked for each feature, set the rules, and read her own library with it. The DjVu decoder is clean-room: written from the DjVu v3 specification without reading DjVuLibre's source, with DjVuLibre's command-line tools used only as a black box to compare against; the [go-djvu README](https://github.com/obulat/go-djvu) records the spec's errors that testing found. Everything else was built the same way, test first against real books: the screenshots above are frames of the app's own test renderer.

## How it is built

The window is native UI from [MyGo](https://github.com/egoist/mygo), in Go. The packages:

| Package | What it is |
|---|---|
| [`go-djvu`](https://github.com/obulat/go-djvu) | DjVu: decoding, rendering, text, outlines, links, metadata, writing |
| `pdfdoc` | PDF through CoreGraphics and PDFKit, called without cgo via [purego](https://github.com/ebitengine/purego) |
| `epub` | EPUB 2 and 3: chapters as blocks, contents, metadata, pictures |
| `ocr` | Text recognition behind one interface: Apple Vision, Tesseract |
| `library`, `wordlist` | Recent books, tabs and saved words, as JSON: no UI, no platform code |
| `booklet` | Booklet imposition and its PDF |
| `cmd/calibre-meta` | Writes a Calibre library's metadata into its DjVu books |

## Privacy

Everything stays on the Mac. Books are read where they are; recent books, tabs, saved words and recognized text are kept in `~/Library/Application Support/DjVu Viewer/`. Apple Vision recognizes text on the device, and Tesseract runs locally. The app goes online only to open a web link from a book, after asking.

## Recent books

Books open again at the page they were left at. Without a book, the window lists the books opened lately: click one to open it, or right-click it to remove it from the list. **File › Open Recent** and the app's Dock menu list them too. The list and the pages are kept in `library.json`, beside the saved words, by package `library`, which like `wordlist` has no UI or platform code.

## PDF

PDF books open like DjVu ones, drawn by macOS's own PDF engine (CoreGraphics, with PDFKit for the text, contents, links and metadata), called without cgo as the Vision OCR is, in package `pdfdoc`. Pages are measured at 300 dpi, so zooming in draws them sharper. Their text selects, saves and searches; a scanned PDF without text can be recognized as a DjVu scan can. Book Info writes DjVu files alone, so it is off for PDFs. Elsewhere than macOS, `pdfdoc` opens nothing.

## EPUB

EPUB books are reflowed rather than drawn: package `epub` reads their chapters into blocks (paragraphs, headings, list items, quotes, preformatted text, pictures and rules, with bold, italic and links), their table of contents (EPUB 3's navigation document or EPUB 2's NCX) and metadata, and the viewer sets the blocks in a column of Georgia about 36 ems wide, building only those in view. The Layout menu sets them as **Single Page** or **Two Pages** side by side, cut to the window as a book's pages are, or as one column to **Scroll**. Pages are measured with the text's own layout, so a paragraph that does not fit is cut between lines and goes on over the page, a heading never ends a page, and each chapter starts one; they are cut a chapter at a time, as they are needed, and anew when the window or the text size changes (a 3,400-paragraph book cuts in about 40 ms). ‹ and ›, ← and →, Space, a click near a page's side, a mouse wheel's notch or a trackpad's swipe (one page a swipe, its momentum aside) turn the page; in Scroll, ‹ and › go between chapters. The text selects and copies as text does; double-click a word and press ⌘S to save it with its sentence, the whole of a paragraph cut across pages. ⌘= and ⌘− size the text, ⌘0 resets it; Contents and search work on the blocks, and the book reopens at the block read. Pictures decode on a goroutine as they come into view. A fixed-layout EPUB, as picture books are made, has its letters set one by one joined back into words, and a notice says its text may read oddly.

## Tabs

Each book opens in a tab of its own; opening a book that is already open shows its tab. The tab bar appears once there are two. **File ▸ New Tab** (⌘T) shows the recent books, **Close Tab** (⌘W) closes one, and ⌃Tab, ⌃⇧Tab, ⌘⇧] and ⌘⇧[ or ⌘1–⌘9 go between them. Each tab keeps its own page, selection, search and contents.

The tabs open when the app quits open again when it starts, each at its page, with the one shown then shown; a book that has been moved or deleted is left out. Only the five tabs shown last keep their books in memory. The others keep just the book's path, greyed in the tab bar, and open it again, at the page it was left at, when shown. A tab still recognizing text or searching stays open until it finishes.

## Scrolling

The pages run one under another, or in spreads of two with the Two Pages layouts, and scroll with the trackpad, the mouse wheel or the scroll bar. The page counter shows the page that fills most of the window, and the book reopens there. Zoomed wider than the window, the pages scroll sideways too. Only the pages in view and a spread either side are rendered; a page not yet rendered shows at its size with a spinner, so the scroll bar doesn't jump.

| Keys | Action |
|---|---|
| → / Space / Page Down, ← / ⇧Space / Page Up | Next, previous page |
| Home, End | First, last page |
| ⌘= / ⌘− | Zoom in, out |
| ⌘0 / ⌘9 | Fit page, fit width |
| ⌘F, ⌘G, ⇧⌘G | Search the book, go to the next or previous hit |
| ⌘C, ⌘A, Esc | Copy the selected text, select the page's text, clear the selection |
| Double-click, then ⌘S | Select a word, then save it |

The Layout menu shows one page, two pages side by side (1–2, 3–4, …), or two pages with the cover alone (1, 2–3, 4–5, …).

## Contents, search and links

**Contents** opens a sidebar with the book's table of contents, where it has one: choosing an entry goes to its page.

**Search** (⌘F) searches the text layer. Type and press Return. It finds words containing what you typed, phrases across several words, and words hyphenated across lines, ignoring case and treating ё as е. Hits are listed with the words around them and highlighted on their pages. Return or ⌘G goes to the next one, ⇧⌘G to the previous; each is selected, so ⌘C copies it and ⌘S saves it.

Links in a book's annotations work as in other viewers. Links to a page go there; the pointer shows a hand, the link's comment shows as a tooltip, and the link is underlined. Links to the web ask before opening in the browser, since scans often carry advertisements over whole pages.

## Recognizing text

Books scanned without OCR have no text to select, save or search. **Recognize Text…**, in a page's context menu or in the search sidebar, recognizes it:
- **Engines:** macOS's own Vision (about 0.2 s a page), and Tesseract where it is installed (`brew install tesseract`, about 1 s a page; it reads more languages, Armenian among them). The dialog lets you choose between them when there are both.
- **Languages:** list them, the most likely first. The first time, they are guessed from the scripts of the book's title; **Add a language…** offers every language the engine reads.
- **Scope:** **This Page**, or **All Pages** without a text layer, in the background with a Stop button. With **Recognize each page without text as I open it**, pages are recognized as you read.

Each book's engine, languages and choice are kept with the recent books. The recognized words are kept in the app's data folder (`ocr/`), one file per book, so a page is recognized only once. The book itself is not changed. Recognized words work as a text layer does: selecting, copying, saving words and searching. A search says how many pages it couldn't search because they have no text yet.

Package `ocr` holds the engines behind one interface, with BCP 47 language tags (`ru`, `tr`, `hy`, `zh-Hans`) whatever codes each engine uses, so other engines, as Android's ML Kit, can join them.

## Book info

**Book Info…** edits the book's metadata (title, author, year, publisher, and any other fields) and its table of contents. Entries can be renamed, given a page, moved, indented under the entry above, removed, or added for the current page. **Save** writes the book in place, safely: a temporary file replaces it only once it's whole and reads back. **Save As…** writes a copy. The pages themselves are copied byte for byte. Metadata is kept the way DjVuLibre's `djvused` keeps it, so other DjVu tools read it. Books made of separate files, one per page, can't be saved yet.

## Selecting text

Books with a hidden text layer, which OCR adds to most scans sold or shared as DjVu, let you select words. Drag across the page to select from one word to another in reading order, or double-click a word. ⌘C or the page's context menu copies the selection, with a space between words and a newline between lines. A click clears the selection. A book without a text layer has nothing to select. The text is the scan's OCR, errors and all.

## Saving words

Double-click a word, or select a word or phrase, then press ⌘S or choose **Save Word…** from the page's context menu. With a finger or a pen, as on a phone or a touch screen, holding a word for about half a second saves it too; a mouse or touchpad press never does, so it stays free for selecting. The dialog fills in:
- the word, without the punctuation around it;
- the sentence it's in, reaching onto the next or previous page where it runs on, with words hyphenated across lines joined;
- the book and page.

Everything is editable, since OCR makes mistakes. Translation and Note are yours to fill in.

**Words** in the toolbar lists the saved words, newest first. **Show** goes to a word's page in the open book, and **Delete** removes it. **Export for Anki…** writes a text file that Anki and AnkiDroid import with File › Import. Its fields are Word, Translation, Sentence (the word in bold), Note and Source.

The words are kept in `words.json` in the app's data folder: `~/Library/Application Support/DjVu Viewer/` on macOS. Package `wordlist` holds them, with no UI or platform code, so a dictionary, a database or a phone app can build on it.

## Booklets

**Booklet…** lays the book out for printing as a booklet: two pages on each side of a landscape A4 or Letter sheet, ordered so that the stack of sheets, folded in half, reads in sequence. A long book can be split into signatures of 16, 32 or 48 pages, which are folded separately and stacked.

**Print…** opens the booklet PDF in Preview: print it with Two-Sided on and Short-Edge binding. **Save PDF…** saves it instead. Pages are printed at up to 300 DPI, so a booklet is roughly half a megabyte per page.

## Test

The tests need a real book, since none ships with the repository:

```bash
DJVU_TEST_FILE=path/to/book.djvu DJVU_CORPUS=path/to/books go test ./...
```

`DJVU_CORPUS` adds comparisons over a whole library. The decoder's own tests, which compare with DjVuLibre's tools, are in [go-djvu](https://github.com/obulat/go-djvu). Tests that need a book skip themselves without one.

`DJVU_TEST_SHOT=out.png` also saves the viewer's first frame.

## License

[MIT](LICENSE). The app doesn't link DjVuLibre, so its GPL doesn't bind a build of it: go-djvu was written without reading DjVuLibre's source, and the tests only run DjVuLibre's command-line tools to compare output.
