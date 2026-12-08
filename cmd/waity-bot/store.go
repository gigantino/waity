package main

import (
	"errors"
	"log"
	"sync"

	"github.com/gigantino/waity/internal/whitelist"
)

var errTaken = errors.New("account already claimed by another Discord user")

type store struct {
	mu            sync.Mutex
	linksPath     string
	whitelistPath string
}

type claim struct {
	replaced *whitelist.Entry
	changed  bool
}

func (s *store) links() map[string]whitelist.Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	links := map[string]whitelist.Entry{}
	if err := whitelist.ReadJSON(s.linksPath, &links); err != nil {
		log.Printf("bot: cannot read %s: %v", s.linksPath, err)
	}
	return links
}

func (s *store) claim(discordID string, account whitelist.Entry) (claim, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	links := map[string]whitelist.Entry{}
	if err := whitelist.ReadJSON(s.linksPath, &links); err != nil {
		return claim{}, err
	}
	for owner, linked := range links {
		if linked.UUID == account.UUID && owner != discordID {
			return claim{}, errTaken
		}
	}

	previous, had := links[discordID]
	entries, err := whitelist.Load(s.whitelistPath)
	if err != nil {
		return claim{}, err
	}

	result := claim{changed: true}
	if had && previous.UUID == account.UUID {
		result.changed = false
	} else if had {
		entries = whitelist.Without(entries, previous.UUID)
		result.replaced = &previous
	}
	entries = whitelist.With(entries, account)
	links[discordID] = account

	if err := whitelist.Save(s.whitelistPath, entries); err != nil {
		return claim{}, err
	}
	if err := whitelist.WriteJSON(s.linksPath, links); err != nil {
		return claim{}, err
	}
	return result, nil
}
