package lobby

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/gigantino/waity/internal/mc"
)

const (
	Protocol     = 777
	Version      = "26.3"
	firstEntity  = 1_000_000
	packetLimit  = 1 << 21
	loginTimeout = 30 * time.Second
	idleTimeout  = 30 * time.Second
	sentWindow   = 30 * time.Second
)

//go:embed world/lobby.rec
var recording []byte

//go:embed world/course.json
var courseJSON []byte

type Home interface {
	Up() bool
	Held() bool
	Allowed(name string) bool
	Wake(name string)
}

type Options struct {
	Name   string
	Host   string
	Port   int32
	Ping   int32
	Denied mc.Text
	Home   Home
}

type Lobby struct {
	opts    Options
	auth    func(name, hash string) (Profile, error)
	course  Course
	key     *rsa.PrivateKey
	public  []byte
	config  []byte
	world   []byte
	mu      sync.Mutex
	players map[*player]struct{}
	sent    map[string]time.Time
	next    int32
}

func New(opts Options) (*Lobby, error) {
	packets, err := ParseRecording(recording)
	if err != nil {
		return nil, err
	}
	var course Course
	if err := json.Unmarshal(courseJSON, &course); err != nil {
		return nil, err
	}
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		return nil, err
	}
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	l := &Lobby{opts: opts, auth: mojang, course: course, key: key, public: public, players: map[*player]struct{}{}, sent: map[string]time.Time{}, next: firstEntity}

	for _, p := range packets {
		if p.Phase == PhaseConfiguration {
			l.config = append(l.config, mc.Frame(p.ID, p.Body)...)
		} else {
			l.world = append(l.world, mc.Frame(p.ID, p.Body)...)
		}
	}
	if len(l.config) == 0 || len(l.world) == 0 {
		return nil, errors.New("lobby: recording holds no configuration or world packets")
	}
	l.config = append(l.config, mc.Frame(configFinish, nil)...)
	go l.keepAlive()
	go l.music()
	return l, nil
}

func (l *Lobby) Count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.players)
}

func (l *Lobby) Follow() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	up := l.opts.Home.Up()
	moved := 0
	for p := range l.players {
		switch {
		case up && p.stage == waiting:
			moved++
			l.depart(p, l.opts.Name+" is up. Teleporting you now!")
		case !up && p.stage == visiting:
			p.stage = waiting
		}
	}
	return moved
}

func (l *Lobby) Sent(name string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	name = strings.ToLower(name)
	at, found := l.sent[name]
	delete(l.sent, name)
	return found && time.Since(at) < sentWindow
}

func (l *Lobby) Serve(conn net.Conn, r *bufio.Reader, name string, protocol int32, visit bool) {
	conn.SetDeadline(time.Now().Add(loginTimeout))
	if protocol != Protocol {
		mc.Kick(conn, mc.Text{Text: l.opts.Name + " runs Minecraft " + Version + ". Switch your game to that version."})
		return
	}
	p, r, err := l.login(conn, r, name)
	if err != nil {
		log.Printf("lobby: %s could not log in: %v", name, err)
		return
	}
	if !visit {
		l.opts.Home.Wake(p.profile.Name)
	}
	if err := l.configure(p, r); err != nil {
		log.Printf("lobby: %s dropped during configuration: %v", p.profile.Name, err)
		return
	}
	conn.SetDeadline(time.Time{})

	if visit {
		p.stage = visiting
	}
	go p.write()
	l.join(p)
	defer l.leave(p)
	for {
		conn.SetReadDeadline(time.Now().Add(idleTimeout))
		id, body, err := mc.ReadPacket(r, packetLimit)
		if err != nil {
			return
		}
		l.handle(p, id, body)
	}
}

func (l *Lobby) join(p *player) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for other := range l.players {
		if other.profile.ID == p.profile.ID {
			other.conn.Close()
			l.remove(other)
		}
	}
	if p.stage == visiting && !l.opts.Home.Up() {
		p.stage = waiting
	}
	if p.stage == waiting {
		l.opts.Home.Wake(p.profile.Name)
	}
	l.next++
	p.entity = l.next
	p.at = l.spawn()
	p.teleport, p.pending = 1, 1

	names := []string{p.profile.Name}
	l.send(p, l.world, commandsPacket("back"), teleportPacket(1, p.at, 0), playerInfoPacket(p.profile, l.opts.Ping))
	for other := range l.players {
		names = append(names, other.profile.Name)
		l.send(p, playerInfoPacket(other.profile, l.opts.Ping), addPlayerPacket(other.entity, other.profile.ID, other.at), skinPartsPacket(other.entity),
			rotateHeadPacket(other.entity, other.at.yaw))
	}
	if l.course.Team != "" {
		l.send(p, teamJoinPacket(l.course.Team, names...))
		l.others(p, teamJoinPacket(l.course.Team, p.profile.Name))
	}
	l.others(p, playerInfoPacket(p.profile, l.opts.Ping), addPlayerPacket(p.entity, p.profile.ID, p.at), skinPartsPacket(p.entity))
	l.players[p] = struct{}{}
	l.everyone(chatPacket(component{Translate: "multiplayer.player.joined", Color: "yellow", With: []string{p.profile.Name}}))
	l.send(p, chatPacket(component{Text: l.notice(p), Color: "green"}))
	log.Printf("lobby: %s joined (%d waiting)", p.profile.Name, len(l.players))
}

func (l *Lobby) leave(p *player) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p.conn.Close()
	l.remove(p)
}

func (l *Lobby) remove(p *player) {
	if p.stage == gone {
		return
	}
	p.stage = gone
	delete(l.players, p)
	close(p.out)
	l.everyone(removeEntityPacket(p.entity), playerInfoRemovePacket(p.profile.ID),
		chatPacket(component{Translate: "multiplayer.player.left", Color: "yellow", With: []string{p.profile.Name}}))
	log.Printf("lobby: %s left (%d waiting)", p.profile.Name, len(l.players))
}

func (l *Lobby) notice(p *player) string {
	switch {
	case p.stage == visiting:
		return "You are visiting the lobby. Type /back to return to " + l.opts.Name + "."
	case l.opts.Home.Held():
		return l.opts.Name + " is in lobby-only mode. The server is not being started right now."
	default:
		return l.opts.Name + " is about to start. You will be teleported there soon!"
	}
}

func (l *Lobby) depart(p *player, note string) {
	p.stage = leaving
	l.sent[strings.ToLower(p.profile.Name)] = time.Now()
	l.send(p, chatPacket(component{Text: note, Color: "green"}), transferPacket(l.opts.Host, l.opts.Port))
	time.AfterFunc(5*time.Second, func() { p.conn.Close() })
}

func (l *Lobby) back(p *player) {
	if p.stage == leaving {
		return
	}
	if l.opts.Home.Up() {
		l.depart(p, "Taking you back to "+l.opts.Name+".")
		return
	}
	p.stage = waiting
	l.send(p, chatPacket(component{Text: l.notice(p), Color: "green"}))
}

func (l *Lobby) keepAlive() {
	for now := range time.Tick(10 * time.Second) {
		l.mu.Lock()
		l.everyone(keepAlivePacket(now.UnixMilli()))
		l.mu.Unlock()
	}
}

func (l *Lobby) handle(p *player, id int32, body *bytes.Reader) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if p.stage == gone {
		return
	}
	next := p.at
	switch id {
	case inAcceptTeleport:
		if confirmed, err := mc.ReadVarInt(body); err == nil && confirmed == p.pending {
			p.pending = 0
		}
		return
	case inChatCommand:
		if command, err := mc.ReadString(body, 256); err == nil && command == "back" {
			l.back(p)
		}
		return
	case inChat:
		if message, err := mc.ReadString(body, 1024); err == nil && message != "" {
			log.Printf("lobby: <%s> %s", p.profile.Name, message)
			l.everyone(chatPacket(component{Translate: "chat.type.text", With: []string{p.profile.Name, message}}))
		}
		return
	case inMovePos:
		var move struct{ X, Y, Z float64 }
		if binary.Read(body, binary.BigEndian, &move) != nil {
			return
		}
		next.x, next.y, next.z = move.X, move.Y, move.Z
	case inMovePosRot:
		var move struct {
			X, Y, Z    float64
			Yaw, Pitch float32
		}
		if binary.Read(body, binary.BigEndian, &move) != nil {
			return
		}
		next.x, next.y, next.z, next.yaw, next.pitch = move.X, move.Y, move.Z, move.Yaw, move.Pitch
	case inMoveRot:
		var move struct{ Yaw, Pitch float32 }
		if binary.Read(body, binary.BigEndian, &move) != nil {
			return
		}
		next.yaw, next.pitch = move.Yaw, move.Pitch
	default:
		return
	}
	if flags, err := body.ReadByte(); err == nil {
		next.onGround = flags&1 != 0
	}
	if p.pending != 0 {
		return
	}
	p.at = next
	l.others(p, positionSyncPacket(p.entity, p.at), rotateHeadPacket(p.entity, p.at.yaw))
	l.referee(p)
}

func (l *Lobby) send(p *player, frames ...[]byte) {
	for _, data := range frames {
		select {
		case p.out <- data:
		default:
			p.conn.Close()
			return
		}
	}
}

func (l *Lobby) others(p *player, frames ...[]byte) {
	for other := range l.players {
		if other != p {
			l.send(other, frames...)
		}
	}
}

func (l *Lobby) everyone(frames ...[]byte) {
	l.others(nil, frames...)
}

func (l *Lobby) spawn() position {
	return position{x: l.course.Spawn[0], y: l.course.Spawn[1], z: l.course.Spawn[2], onGround: true}
}
