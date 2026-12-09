package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/gigantino/waity/internal/rcon"
)

const (
	chatLength    = 256
	discordLength = 2000
	unheard       = "💤"
)

var announced = regexp.MustCompile(`^\[[0-9:]{8}\] \[Server thread/INFO\]: System chat: (.+)$`)

var spoken = regexp.MustCompile(`^\[[0-9:]{8}\] \[Async Chat Thread - #\d+/INFO\]: (?:\[Not Secure\] )?<(\w{1,16})> (.+)$`)

func said(line string) (string, bool) {
	line = strings.TrimRight(line, "\r")
	if match := spoken.FindStringSubmatch(line); match != nil {
		return "**" + strings.ReplaceAll(match[1], "_", `\_`) + "**: " + match[2], true
	}
	if match := announced.FindStringSubmatch(line); match != nil {
		return system(match[1]), true
	}
	return "", false
}

func system(text string) string {
	return "`" + strings.ReplaceAll(text, "`", "'") + "`"
}

func heard(content string, attachments int) string {
	text := strings.Join(strings.Fields(strings.ReplaceAll(content, "§", "")), " ")
	if attachments > 0 {
		text = strings.TrimSpace(text + " [attachment]")
	}
	if runes := []rune(text); len(runes) > chatLength {
		text = string(runes[:chatLength])
	}
	return text
}

func chatLine(name, text string) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.Encode(map[string]any{
		"text":  "[Discord] ",
		"color": "blue",
		"extra": []map[string]string{{"text": "<" + name + "> " + text, "color": "white"}},
	})
	return strings.TrimSpace(out.String())
}

func batches(lines []string, limit int) []string {
	var all []string
	current := ""
	for _, line := range lines {
		if current != "" && len(current)+1+len(line) > limit {
			all = append(all, current)
			current = ""
		}
		if current != "" {
			current += "\n"
		}
		current += line
	}
	if current != "" {
		all = append(all, current)
	}
	return all
}

type tail struct {
	path   string
	file   *os.File
	rest   []byte
	polled bool
}

func (t *tail) lines() []string {
	first := !t.polled
	t.polled = true
	info, err := os.Stat(t.path)
	if err != nil {
		return nil
	}
	if t.file != nil {
		open, err := t.file.Stat()
		position, _ := t.file.Seek(0, io.SeekCurrent)
		if err != nil || !os.SameFile(open, info) || info.Size() < position {
			t.file.Close()
			t.file, t.rest = nil, nil
		}
	}
	if t.file == nil {
		file, err := os.Open(t.path)
		if err != nil {
			return nil
		}
		if first {
			file.Seek(0, io.SeekEnd)
		}
		t.file = file
	}
	fresh, _ := io.ReadAll(t.file)
	t.rest = append(t.rest, fresh...)
	end := bytes.LastIndexByte(t.rest, '\n')
	if end < 0 {
		return nil
	}
	lines := strings.Split(string(t.rest[:end]), "\n")
	t.rest = append([]byte(nil), t.rest[end+1:]...)
	return lines
}

func (b *bot) showChat(ctx context.Context, s *discordgo.Session) {
	source := &tail{path: b.gameLog}
	tips := &tail{path: b.tipLog}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		var messages []string
		for _, line := range source.lines() {
			if message, ok := said(line); ok {
				messages = append(messages, message)
			}
		}
		for _, tip := range tips.lines() {
			if tip != "" {
				messages = append(messages, system("pro tip: "+tip))
			}
		}
		for _, content := range batches(messages, discordLength) {
			_, err := s.ChannelMessageSendComplex(b.chat, &discordgo.MessageSend{
				Content:         content,
				AllowedMentions: &discordgo.MessageAllowedMentions{},
			})
			if err != nil {
				log.Printf("bot: cannot post the game chat: %v", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (b *bot) hear(s *discordgo.Session, m *discordgo.MessageCreate) {
	if m.ChannelID != b.chat || m.Author == nil || m.Author.Bot {
		return
	}
	text := heard(m.ContentWithMentionsReplaced(), len(m.Attachments))
	if text == "" {
		return
	}
	name := m.Author.DisplayName()
	if m.Member != nil && m.Member.Nick != "" {
		name = m.Member.Nick
	}
	if linked, ok := b.store.links()[m.Author.ID]; ok {
		name = linked.Name
	}
	target, err := rcon.FromProperties(b.properties)
	reply := ""
	if err == nil {
		reply, err = target.Exec("tellraw @a "+chatLine(name, text), 5*time.Second)
	}
	if err != nil || reply != "" {
		if err := s.MessageReactionAdd(m.ChannelID, m.ID, unheard); err != nil {
			log.Printf("bot: cannot mark a message nobody saw: %v", err)
		}
	}
}
