package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/gigantino/waity/internal/rcon"
	"github.com/gigantino/waity/internal/tips"
)

func (g *gate) tip(ctx context.Context) {
	if g.cfg.tips == "" {
		return
	}
	if g.cfg.tipLog != "" {
		if err := os.WriteFile(g.cfg.tipLog, nil, 0o644); err != nil {
			log.Printf("waity: tips: %v", err)
		}
	}
	tipper := tips.Tipper{Path: g.cfg.tips}
	ticker := time.NewTicker(g.cfg.tipEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		target, err := rcon.FromProperties(filepath.Join(g.cfg.dir, "server.properties"))
		if err != nil {
			log.Printf("waity: tips: %v", err)
			return
		}
		session, err := target.Open(5 * time.Second)
		if err != nil {
			continue
		}
		tip, err := tipper.Tick(session)
		session.Close()
		if err != nil {
			log.Printf("waity: tips: %v", err)
		} else if tip != "" {
			log.Printf("waity: tip: %s", tip)
			if g.cfg.tipLog != "" {
				if err := tips.Record(g.cfg.tipLog, tip); err != nil {
					log.Printf("waity: tips: %v", err)
				}
			}
		}
	}
}
