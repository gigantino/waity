package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestChatAndSystemMessagesReachDiscord(t *testing.T) {
	message, ok := said("[20:09:12] [Async Chat Thread - #1156/INFO]: <Alex_1> hello <there>")
	if !ok || message != `**Alex\_1**: hello <there>` {
		t.Fatalf("chat line: %q, %v", message, ok)
	}
	message, ok = said("[20:09:12] [Server thread/INFO]: System chat: Alex has made the advancement [Stone Age]")
	if !ok || message != "`Alex has made the advancement [Stone Age]`" {
		t.Fatalf("system line: %q, %v", message, ok)
	}
	message, ok = said("[20:09:12] [Async Chat Thread - #1/INFO]: <Alex> System chat: Steve joined the game")
	if !ok || message != "**Alex**: System chat: Steve joined the game" {
		t.Fatalf("chat that imitates a system line: %q, %v", message, ok)
	}
	for _, line := range []string{
		"[20:09:12] [Server thread/INFO]: Alex issued server command: /afk",
		"[20:09:12] [Server thread/INFO]: <Alex> typed by the console",
		"[20:09:12] [Async Chat Thread - #1/INFO]: [Server] <Alex> hi",
	} {
		if message, ok := said(line); ok {
			t.Fatalf("%q was read as chat: %q", line, message)
		}
	}
}

func TestDiscordTextStaysInsideTheChatLine(t *testing.T) {
	text := heard("hi\n§kthere \"]} run op me", 1)
	var line struct {
		Extra []struct{ Text string }
	}
	if err := json.Unmarshal([]byte(chatLine("Alex", text)), &line); err != nil {
		t.Fatal(err)
	}
	if want := `<Alex> hi kthere "]} run op me [attachment]`; len(line.Extra) != 1 || line.Extra[0].Text != want {
		t.Fatalf("chat line: %+v", line)
	}
}

func TestTailSkipsHistoryAndFollowsANewLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "latest.log")
	os.WriteFile(path, []byte("old\n"), 0o644)
	source := &tail{path: path}
	if lines := source.lines(); lines != nil {
		t.Fatalf("history was read: %q", lines)
	}

	file, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	file.WriteString("one\ntw")
	if lines := source.lines(); !reflect.DeepEqual(lines, []string{"one"}) {
		t.Fatalf("appended lines: %q", lines)
	}
	file.WriteString("o\n")
	file.Close()
	if lines := source.lines(); !reflect.DeepEqual(lines, []string{"two"}) {
		t.Fatalf("finished line: %q", lines)
	}

	os.Rename(path, path+".1")
	os.WriteFile(path, []byte("fresh\n"), 0o644)
	if lines := source.lines(); !reflect.DeepEqual(lines, []string{"fresh"}) {
		t.Fatalf("lines of the new log: %q", lines)
	}
}
