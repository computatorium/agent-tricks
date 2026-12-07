package research

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	defaultBrokerResultLimit = 6
	BrokerPassageLimit       = 3
	MaxBrokerQuery           = 240
)

// Broker handles public evidence requests outside restricted agent processes.
type Broker struct {
	Client        *http.Client
	SearchEnabled bool
	ReadEnabled   bool
}

func NewBroker(allowRead bool) *Broker {
	return &Broker{Client: PublicClient(), SearchEnabled: true, ReadEnabled: allowRead}
}

func (b *Broker) Search(ctx context.Context, base Search, terms string) (Search, []Source, error) {
	if !b.SearchEnabled {
		return Search{}, nil, errors.New("research.search is disabled")
	}
	terms = strings.TrimSpace(terms)
	if !utf8.ValidString(terms) || utf8.RuneCountInString(terms) > MaxBrokerQuery || strings.IndexFunc(terms, unicode.IsControl) >= 0 {
		return Search{}, nil, errors.New("public query must be one line of at most 240 characters")
	}
	providers := base.Requested
	if len(providers) == 0 && !base.Automatic {
		providers = base.Providers
		// Older briefs saved expanded groups. Both OpenAlex aliases were part
		// of the papers and all groups, alongside arXiv and Crossref.
		if slices.Contains(providers, "arxiv") && slices.Contains(providers, "crossref") &&
			slices.Contains(providers, "openalex") && slices.Contains(providers, "preprints") {
			providers = slices.DeleteFunc(slices.Clone(providers), func(p string) bool {
				return p == "openalex" || p == "preprints"
			})
		}
	}
	s, err := NewSearchWith(terms, providers, base.Since, base.Until, SearchOptions{Scrape: base.Scrape})
	if err != nil {
		return s, nil, err
	}
	s.Limit = defaultBrokerResultLimit
	if base.Limit > 0 {
		s.Limit = base.Limit
	}
	return Find(ctx, b.Client, s, s.Limit)
}

func (b *Broker) Read(ctx context.Context, source Source, match string) (Passage, error) {
	if !b.ReadEnabled {
		return Passage{}, errors.New("research.read is disabled")
	}
	return Read(ctx, b.Client, source, match)
}
