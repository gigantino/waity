package tips

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/gigantino/waity/internal/files"
)

type Console interface {
	Run(command string) (string, error)
}

type Tipper struct {
	Path string
	seen map[string]string
	deck []string
	read time.Time
	last string
}

var reading = regexp.MustCompile(`(\S+) has the following entity data: (\[[^\]]*\])`)

func (t *Tipper) Tick(console Console) (string, error) {
	now := map[string]string{}
	for _, field := range []string{"Pos", "Rotation"} {
		out, err := console.Run("execute as @a run data get entity @s " + field)
		if err != nil {
			return "", err
		}
		for _, match := range reading.FindAllStringSubmatch(out, -1) {
			now[match[1]] += match[2]
		}
	}
	moved := false
	for name, where := range now {
		if t.seen[name] != where {
			moved = true
		}
	}
	t.seen = now
	if !moved {
		return "", nil
	}
	tip, err := t.draw()
	if err != nil || tip == "" {
		return "", err
	}
	_, err = console.Run("tellraw @a " + message(tip))
	return tip, err
}

func (t *Tipper) draw() (string, error) {
	if info, err := os.Stat(t.Path); err == nil && !info.ModTime().Equal(t.read) {
		t.deck, t.read = nil, info.ModTime()
	}
	if len(t.deck) == 0 {
		all, err := Load(t.Path)
		if err != nil {
			return "", err
		}
		t.deck = all
		if len(t.deck) == 0 {
			return "", nil
		}
		rand.Shuffle(len(t.deck), func(i, j int) { t.deck[i], t.deck[j] = t.deck[j], t.deck[i] })
		if end := len(t.deck) - 1; end > 0 && t.deck[end] == t.last {
			t.deck[0], t.deck[end] = t.deck[end], t.deck[0]
		}
	}
	end := len(t.deck) - 1
	t.last = t.deck[end]
	t.deck = t.deck[:end]
	return t.last, nil
}

func message(tip string) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.Encode(map[string]any{
		"text":  "pro tip: ",
		"color": "gold",
		"extra": []map[string]string{{"text": tip, "color": "white"}},
	})
	return strings.TrimSpace(out.String())
}

func Record(path, tip string) error {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.WriteString(tip + "\n")
	return err
}

func Load(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var all []string
	for _, line := range strings.Split(string(raw), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			all = append(all, line)
		}
	}
	return all, nil
}

func Save(path string, all []string) error {
	return files.Replace(path, []byte(strings.Join(all, "\n")+"\n"))
}
