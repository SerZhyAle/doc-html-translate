package htmlgen

import (
	"fmt"
	"hash/fnv"

	"doc-html-translate/internal/epub"
)

// ReaderKey derives the id that namespaces a book's saved reading position in
// localStorage. It is built from what the conversion cannot change - the
// source file's name and size, plus the title and page count as extracted,
// before any translation - so chapter pages and index.html, written before and
// after translation, agree on it, while two books that merely share a title
// and page count do not. The pipeline stores it on the book once
// (epub.Book.ReaderKey) right after extraction.
func ReaderKey(sourceName string, sourceSize int64, title string, pages int) string {
	h := fnv.New64a()
	_, _ = fmt.Fprintf(h, "%s\x00%d\x00%s\x00%d", sourceName, sourceSize, title, pages)
	return fmt.Sprintf("%016x", h.Sum64())
}

// readerKey returns the book's reading-position key, deriving it on first use
// for a caller that did not set one. It is stored on the book either way, so a
// later call - after the title was translated - still returns the same key.
func readerKey(book *epub.Book) string {
	if book.ReaderKey == "" {
		book.ReaderKey = ReaderKey("", 0, book.Title, len(book.Spine))
	}
	return book.ReaderKey
}

// BookmarkKey derives the split-independent id that namespaces a book's local
// bookmarks in localStorage. Unlike ReaderKey it omits the split page count so
// re-converting the same source book with different page splits keeps saved
// bookmarks attached to the book and lets the reader surface a recovery notice
// when a target page or anchor moved. Built from the source file name, byte
// size, and pre-translation title using FNV-1a 64-bit, matching extension/src/bookmarks.js.
func BookmarkKey(sourceName string, sourceSize int64, title string) string {
	h := fnv.New64a()
	_, _ = fmt.Fprintf(h, "%s\x00%d\x00%s", sourceName, sourceSize, title)
	return fmt.Sprintf("%016x", h.Sum64())
}

// bookmarkKey returns the book's bookmark key, deriving and caching it on first
// use so chapter pages (written before translation) and index.html (written
// after translation) always agree on the same key.
func bookmarkKey(book *epub.Book) string {
	if book.BookmarkKey == "" {
		book.BookmarkKey = BookmarkKey("", 0, book.Title)
	}
	return book.BookmarkKey
}
