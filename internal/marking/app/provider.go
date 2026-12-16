package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/marking/domain"
)

func (s *Service) providerForVersion(ctx context.Context, versionID, advertiserID uuid.UUID) (domain.Provider, error) {
	if !s.Config.PreferVKForNewCreatives {
		return domain.ProviderYandex, nil
	}
	if s.Publishers == nil {
		return "", errors.New("marking: VK rollout requires a version publisher source")
	}
	publishers, err := s.Publishers.PublisherIDs(ctx, versionID)
	if err != nil {
		return "", err
	}
	if len(publishers) == 0 {
		return domain.ProviderYandex, nil
	}
	platform, err := s.Accounts.Platform(ctx)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(platform.Address) == "" {
		return domain.ProviderYandex, nil
	}
	participants := append([]uuid.UUID{advertiserID}, publishers...)
	for _, id := range participants {
		org, err := s.Accounts.Details(ctx, id)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(org.Address) == "" {
			return domain.ProviderYandex, nil
		}
	}
	return domain.ProviderVK, nil
}

// providerAdapter is called with the ORD record locked in the current transaction.
func (s *Service) providerAdapter(ctx context.Context, ref domain.ObjectRef) (domain.Provider, domain.OrdAPI, error) {
	provider := domain.ProviderYandex
	if s.Providers != nil {
		var err error
		provider, err = s.Providers.ProviderFor(ctx, ref)
		if err != nil {
			return "", nil, fmt.Errorf("resolve ORD provider for %s: %w", ref, err)
		}
	}
	api := s.ProviderAdapters[provider]
	if provider == domain.ProviderYandex && api == nil {
		api = s.Ord
	}
	if api == nil {
		return "", nil, fmt.Errorf("marking: ORD adapter for %q is not configured", provider)
	}
	return provider, api, nil
}
