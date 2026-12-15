package gitsvc

import (
	"context"

	gitdom "github.com/Paca-AI/api/internal/domain/git"
	"github.com/Paca-AI/api/internal/platform/gitprovider"
)

// reviewLister is the optional provider surface behind the review_list
// capability, mirroring how ListIssues reaches IssueLister.
type reviewLister interface {
	ListReviews(ctx context.Context, req gitprovider.PagedCRRequest) (gitprovider.ReviewPage, error)
}

// ListReviews pages a change request's submitted reviews when the provider
// supports it. A review whose findings live only in its body carries no
// threads, so ListThreads cannot surface it.
func (s *Service) ListReviews(ctx context.Context, sc Scope, number, cursor string) (gitprovider.ReviewPage, error) {
	t, err := s.resolve(ctx, sc)
	if err != nil {
		return gitprovider.ReviewPage{}, err
	}
	if err := s.need(ctx, t.repo.ProviderID, func(c gitprovider.Capabilities) bool { return c.ReviewList }); err != nil {
		return gitprovider.ReviewPage{}, err
	}
	lister, ok := t.api.(reviewLister)
	if !ok {
		return gitprovider.ReviewPage{}, gitdom.ErrUnsupported
	}
	page, err := run(s, ctx, sc, t, "review.list", subjectLabel(gitprovider.SubjectChangeRequest, number), func() (gitprovider.ReviewPage, error) {
		return lister.ListReviews(ctx, gitprovider.PagedCRRequest{Target: t.target, Number: number, Cursor: cursor})
	})
	page.Items = nonNil(page.Items)
	return page, err
}
