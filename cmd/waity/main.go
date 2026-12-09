package main

import (
	"context"
	"flag"
	"log"
	"net"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/gigantino/waity/internal/lobby"
	"github.com/gigantino/waity/internal/mc"
	"github.com/gigantino/waity/internal/props"
)

type config struct {
	dir         string
	backend     string
	level       string
	public      string
	port        int32
	hold        string
	idle        time.Duration
	boot        time.Duration
	tips        string
	tipEvery    time.Duration
	tipLog      string
	players     string
	name        string
	description string
	version     string
	maxPlayers  int
	denied      mc.Text
}

func main() {
	dir := flag.String("dir", ".", "Paper server directory holding start.sh, server.properties and whitelist.json")
	listen := flag.String("listen", ":25565", "public address players connect to")
	public := flag.String("public", "", "hostname or IP players use to reach this machine, needed to move them between the lobby and the server")
	idle := flag.Duration("idle", 10*time.Minute, "stop the server after this long with nobody online")
	hold := flag.String("hold", "", "while this file exists the server is not started and players stay in the lobby")
	boot := flag.Duration("boot", 5*time.Minute, "give up on a server that has not come up after this long")
	name := flag.String("name", "Minecraft", "server name shown in the server list and in lobby messages")
	description := flag.String("description", "", "second line shown in the server list while asleep")
	version := flag.String("version", "Paper "+lobby.Version, "version name shown in the server list while asleep")
	maxPlayers := flag.Int("max-players", 20, "player slots shown in the server list while asleep")
	deniedHint := flag.String("denied-hint", "", "second line of the kick message for players who are not whitelisted")
	ping := flag.Int("lobby-ping", 0, "ping in milliseconds shown for every player in the lobby")
	tipsPath := flag.String("tips", "", "file with one tip per line, broadcast on the server while players are moving")
	tipEvery := flag.Duration("tip-every", 5*time.Minute, "time between tips")
	tipLog := flag.String("tip-log", "", "file that gets a line for every tip shown, read by waity-bot to post tips in its chat channel")
	playersPath := flag.String("players", "", "file kept up to date with how many players are on the server and in the lobby, read by waity-bot")
	flag.Parse()
	log.SetFlags(0)

	if *public == "" {
		log.Fatal("waity: -public is required")
	}
	_, port, err := net.SplitHostPort(*listen)
	if err != nil {
		log.Fatal(err)
	}
	publicPort, err := strconv.Atoi(port)
	if err != nil {
		log.Fatal(err)
	}
	server, err := props.Load(filepath.Join(*dir, "server.properties"))
	if err != nil {
		log.Fatal(err)
	}
	if server["server-port"] == "" {
		log.Fatal("waity: no server-port in server.properties")
	}
	if level, _ := strconv.Atoi(server["function-permission-level"]); level < 3 {
		log.Print("waity: /lobby needs function-permission-level=3 in server.properties")
	}
	denied := mc.Text{Text: "You are not whitelisted.", Color: "red"}
	if *deniedHint != "" {
		denied.Text += "\n"
		denied.Extra = []mc.Text{{Text: *deniedHint, Color: "gray"}}
	}

	g := &gate{
		wake: make(chan string, 1),
		cfg: config{
			dir:         *dir,
			backend:     net.JoinHostPort("127.0.0.1", server["server-port"]),
			level:       server["level-name"],
			public:      *public,
			port:        int32(publicPort),
			hold:        *hold,
			idle:        *idle,
			boot:        *boot,
			tips:        *tipsPath,
			tipEvery:    *tipEvery,
			tipLog:      *tipLog,
			players:     *playersPath,
			name:        *name,
			description: *description,
			version:     *version,
			maxPlayers:  *maxPlayers,
			denied:      denied,
		},
	}
	g.lobby, err = lobby.New(lobby.Options{Name: *name, Host: *public, Port: int32(publicPort), Ping: int32(*ping), Denied: denied, Home: g})
	if err != nil {
		log.Fatal(err)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()

	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	defer listener.Close()
	log.Printf("waity: listening on %s, server at %s", *listen, g.cfg.backend)
	go g.accept(listener)
	g.supervise(ctx)
}
