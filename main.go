// Djvu-viewer opens DjVu books in a native MyGo window, rendering pages with
// the pure-Go decoder in package djvu.
//
//	go run . [book.djvu]
package main

import (
	"log"
	"path/filepath"

	"github.com/obulat/djvu-viewer/library"
	"github.com/obulat/djvu-viewer/ocr"
	"github.com/obulat/djvu-viewer/wordlist"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	// The name of the data folder, where saved words are kept, whatever
	// the executable is called.
	mygo.App.SetName("DjVu Viewer")
	v := newViewer()
	// Files opened from Finder, dropped on the Dock icon or passed on the
	// command line.
	mygo.App.OnOpenFile(func(path string) {
		v.open(path)
	})
	// The page the reader stopped on, if not yet written down.
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { v.savePages() })
	mygo.App.WhenReady(func() {
		if dir, err := mygo.App.Path(mygo.PathUserData); err == nil {
			v.store = wordlist.OpenFile(filepath.Join(dir, "words.json"))
			v.library = library.OpenFile(filepath.Join(dir, "library.json"))
			v.ocrCache = ocr.NewCache(filepath.Join(dir, "ocr"))
			v.restoreTabs()
		} else {
			log.Printf("words and recent books will not be kept: %v", err)
		}
		// The system's recent documents: the Dock menu, and Open Recent.
		v.opened = func(path string) {
			if err := mygo.App.AddRecentDocument(path); err != nil {
				log.Println(err)
			}
		}
		mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
			{Role: mygo.RoleAppMenu},
			{Label: "File", Submenu: []*mygo.MenuItem{
				{Label: "New Tab", Accelerator: "CmdOrCtrl+T", Click: func(*mygo.MenuItem, *mygo.Window) {
					v.post(v.newTab)
				}},
				{Label: "Open…", Accelerator: "CmdOrCtrl+O", Click: func(*mygo.MenuItem, *mygo.Window) { v.chooseFile() }},
				{Role: mygo.RoleOpenRecent},
				mygo.Separator(),
				{Label: "Close Tab", Accelerator: "CmdOrCtrl+W", Click: func(*mygo.MenuItem, *mygo.Window) {
					v.post(func() {
						if len(v.tabs) == 1 && v.path == "" {
							v.win.Close() // the last tab, empty: the window
							return
						}
						v.closeTab(v.index())
					})
				}},
			}},
			{Role: mygo.RoleEditMenu},
			{Role: mygo.RoleWindowMenu},
		}))
		v.win = mygo.NewWindow(mygo.WindowOptions{
			Title:   "DjVu Viewer",
			Width:   1100,
			Height:  1000,
			Content: ui.View(v.view),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
