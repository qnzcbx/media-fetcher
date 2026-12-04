package desktop

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"media-fetcher/core/ebook"
)

var bookReadSlots = make(chan struct{}, 2)
var errBookSession = errors.New("电子书阅读权限已失效，请重新打开")

type BookContentsItem struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Level   int    `json:"level"`
	Chapter int    `json:"chapter"`
	Anchor  string `json:"anchor"`
}

type LocalBook struct {
	Title        string             `json:"title"`
	Author       string             `json:"author"`
	Language     string             `json:"language"`
	Description  string             `json:"description"`
	Cover        string             `json:"cover"`
	ReadingOrder []int              `json:"readingOrder"`
	ChapterCount int                `json:"chapterCount"`
	Contents     []BookContentsItem `json:"contents"`
	PositionKey  string             `json:"positionKey"`
}

func (s *DesktopService) OpenLocalBook(token string) (LocalBook, error) {
	session, err := s.openBook(token)
	if err != nil {
		return LocalBook{}, err
	}
	if !validBookFile(session) {
		return LocalBook{}, errBookSession
	}
	b := session.book
	key := sha256.Sum256([]byte(session.record.ID + "\x00" + session.record.FileIdentity + "\x00" + b.Fingerprint))
	out := LocalBook{Title: b.Title, Author: b.Author, Language: b.Language, Description: b.Description,
		ChapterCount: len(b.Chapters), ReadingOrder: b.ReadingOrder, Contents: make([]BookContentsItem, 0, len(b.Outline)),
		PositionKey: fmt.Sprintf("%x", key),
	}
	for i, item := range b.Outline {
		out.Contents = append(out.Contents, BookContentsItem{ID: strconv.Itoa(i), Title: item.Title, Level: item.Level, Chapter: item.Chapter, Anchor: bookAnchor(item.Anchor)})
	}
	if b.Cover != "" {
		out.Cover = s.bookResource(token, session, b.Cover)
	}
	return out, nil
}

func (s *DesktopService) openBook(token string) (*localViewSession, error) {
	s.viewerMu.Lock()
	session := s.localSessionLocked(token)
	if session == nil || session.record.Kind != "document" || !strings.EqualFold(filepath.Ext(session.record.FinalPath), ".epub") {
		s.viewerMu.Unlock()
		return nil, errBookSession
	}
	if session.book != nil {
		s.viewerMu.Unlock()
		return session, nil
	}
	primary := session.assets[0]
	s.viewerMu.Unlock()
	f, err := s.openSessionAsset(session, primary)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			s.closeSessionAsset(session, f)
		}
	}()
	select {
	case bookReadSlots <- struct{}{}:
		defer func() { <-bookReadSlots }()
	case <-session.ctx.Done():
		return nil, errBookSession
	}
	stat, err := f.Stat()
	if err != nil {
		return nil, err
	}
	b, err := ebook.Open(f, stat.Size())
	if err != nil {
		return nil, err
	}
	s.viewerMu.Lock()
	defer s.viewerMu.Unlock()
	if session.ctx.Err() != nil {
		return nil, errBookSession
	}
	if session.book == nil {
		session.book, session.bookFile = b, f
		session.bookImages = make(map[string]int)
		keep = true
	}
	return session, nil
}

func validBookFile(session *localViewSession) bool {
	info, err := session.bookFile.Stat()
	return err == nil && fileIdentity(info) == session.record.FileIdentity && session.ctx.Err() == nil
}

func bookAnchor(anchor string) string {
	if anchor == "" {
		return ""
	}
	return "epub-ref-" + base64.RawURLEncoding.EncodeToString([]byte(anchor))
}

func (s *DesktopService) bookResource(token string, session *localViewSession, name string) string {
	s.viewerMu.Lock()
	defer s.viewerMu.Unlock()
	if session.ctx.Err() != nil {
		return ""
	}
	index, ok := session.bookImages[name]
	if !ok {
		index = len(session.assets)
		session.bookImages[name] = index
		session.assets = append(session.assets, localAsset{recordID: session.record.ID, mimeType: "application/octet-stream", bookImage: name})
	}
	return viewerURL(token, index)
}

func (s *DesktopService) ReadLocalBookChapter(token string, index int) (LocalDocument, error) {
	session, err := s.openBook(token)
	if err != nil {
		return LocalDocument{}, err
	}
	if !validBookFile(session) {
		return LocalDocument{}, errBookSession
	}
	select {
	case bookReadSlots <- struct{}{}:
		defer func() { <-bookReadSlots }()
	case <-session.ctx.Done():
		return LocalDocument{}, errBookSession
	}
	b := session.book
	source, err := b.Chapter(index)
	if err != nil {
		return LocalDocument{}, err
	}
	doc, err := renderLocalDocument(source, func(raw string) string {
		name, _, ok := b.ImageReference(index, raw)
		if !ok {
			return ""
		}
		return s.bookResource(token, session, name)
	}, func(raw string) []html.Attribute {
		target, ok := b.Link(index, raw)
		if !ok {
			return nil
		}
		return []html.Attribute{{Key: "href", Val: "#"}, {Key: "data-reader-chapter", Val: strconv.Itoa(target.Chapter)}, {Key: "data-reader-anchor", Val: bookAnchor(target.Anchor)}}
	})
	if !validBookFile(session) {
		return LocalDocument{}, errBookSession
	}
	return doc, err
}
