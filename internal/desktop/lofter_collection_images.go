package desktop

import (
	"context"
	"time"

	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
	"media-fetcher/core/media"
)

type lofterImageCheck struct {
	id     string
	cancel context.CancelFunc
}

func (s *DesktopService) cancelLofterImageCheckLocked() {
	if s.lofterImageCheck != nil {
		s.lofterImageCheck.cancel()
		s.lofterImageCheck = nil
	}
}

func (s *DesktopService) CancelLofterCollectionImages(requestID string) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.lofterImageCheck != nil && s.lofterImageCheck.id == requestID {
		s.cancelLofterImageCheckLocked()
	}
}

func (s *DesktopService) VerifyLofterCollectionImages(rawURL, accountID, requestID string) ([]extractor.LofterCollectionItem, error) {
	if !taskIDPattern.MatchString(requestID) {
		return nil, classifyMediaError(extractor.ErrInvalidURL)
	}
	canonical := lofter.CleanSource(rawURL)
	s.snapshotMu.Lock()
	snap := s.snapshot
	if snap == nil || snap.siteID != lofter.SiteID || snap.canonicalURL != canonical ||
		snap.accountID != accountID || snap.media.LofterCollection == nil {
		s.snapshotMu.Unlock()
		return nil, classifyMediaError(extractor.ErrResourceExpired)
	}
	s.cancelLofterImageCheckLocked()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	check := &lofterImageCheck{id: requestID, cancel: cancel}
	s.lofterImageCheck = check
	original := snap.media
	s.snapshotMu.Unlock()

	defer func() {
		s.snapshotMu.Lock()
		defer s.snapshotMu.Unlock()
		if s.lofterImageCheck == check {
			s.lofterImageCheck = nil
		}
	}()
	finish := s.useAccount(lofter.SiteID, accountID)
	defer finish()
	ext, err := s.registry.Find(canonical)
	if err != nil {
		return nil, classifyMediaError(err)
	}
	works := media.CheckLofterCollectionImages(ctx, ext, original.LofterCollection.Works, accountID)

	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.snapshot != snap || s.lofterImageCheck != check {
		return nil, classifyMediaError(context.Canceled)
	}
	updated := *original
	collection := *original.LofterCollection
	collection.Works = works
	updated.LofterCollection = &collection
	snap.media = &updated
	return works, nil
}
