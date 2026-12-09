package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/gigantino/waity/internal/rcon"
)

type bot struct {
	store      *store
	properties string
	address    string
	skins      string
	tips       *tipBook
	gameLog    string
	tipLog     string
	chat       string
	role       string
}

func main() {
	dir := flag.String("dir", ".", "server directory holding whitelist.json and server.properties")
	links := flag.String("links", "links.json", "file recording which Discord user whitelisted which account")
	address := flag.String("address", "", "server address shown to players")
	skins := flag.String("skins", "https://nmsr.nickac.dev", "NMSR instance that renders the skin preview")
	tipsPath := flag.String("tips", "", "file with one pro tip per line that admins manage with /protip")
	playersPath := flag.String("players", "", "file written by waity -players, shown as the bot's status")
	tipLog := flag.String("tip-log", "", "file written by waity -tip-log, so the chat channel shows the tips too")
	chat := flag.String("chat", "", "id of the Discord channel that mirrors the game chat")
	role := flag.String("role", "", "id of the Discord role given to every member who whitelists an account")
	flag.Parse()
	log.SetFlags(0)

	token := os.Getenv("DISCORD_TOKEN")
	if token == "" {
		log.Fatal("bot: DISCORD_TOKEN is not set")
	}
	b := &bot{
		store:      &store{linksPath: *links, whitelistPath: filepath.Join(*dir, "whitelist.json")},
		properties: filepath.Join(*dir, "server.properties"),
		address:    *address,
		skins:      strings.TrimRight(*skins, "/"),
		tips:       &tipBook{path: *tipsPath},
		gameLog:    filepath.Join(*dir, "logs", "latest.log"),
		tipLog:     *tipLog,
		chat:       *chat,
		role:       *role,
	}

	session, err := discordgo.New("Bot " + token)
	if err != nil {
		log.Fatal(err)
	}
	session.Identify.Intents = discordgo.IntentsNone
	session.AddHandler(b.handle)
	if b.chat != "" {
		session.Identify.Intents = discordgo.IntentsGuildMessages | discordgo.IntentMessageContent
		session.AddHandler(b.hear)
	}
	if err := session.Open(); err != nil {
		log.Fatalf("bot: cannot connect to Discord: %v", err)
	}
	defer session.Close()

	minLength := 3
	guildOnly := []discordgo.InteractionContextType{discordgo.InteractionContextGuild}
	commands := []*discordgo.ApplicationCommand{{
		Name:        "whitelist",
		Description: "Whitelist your Minecraft account on the server",
		Contexts:    &guildOnly,
		Options: []*discordgo.ApplicationCommandOption{{
			Type:        discordgo.ApplicationCommandOptionString,
			Name:        "username",
			Description: "Your Minecraft username",
			Required:    true,
			MinLength:   &minLength,
			MaxLength:   16,
		}},
	}}
	if *tipsPath != "" {
		commands = append(commands, tipCommand(&guildOnly))
	}
	if _, err := session.ApplicationCommandBulkOverwrite(session.State.User.ID, os.Getenv("DISCORD_GUILD_ID"), commands); err != nil {
		log.Fatalf("bot: cannot register the commands: %v", err)
	}
	log.Printf("bot: online as %s", session.State.User.Username)

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	if *playersPath != "" {
		go showPlayers(ctx, session, *playersPath)
	}
	if b.chat != "" {
		go b.showChat(ctx, session)
	}
	if b.role != "" {
		go b.grantAll(session)
	}
	<-ctx.Done()
}

func (b *bot) handle(s *discordgo.Session, i *discordgo.InteractionCreate) {
	switch i.Type {
	case discordgo.InteractionApplicationCommand:
		switch i.ApplicationCommandData().Name {
		case "whitelist":
			b.whitelistCommand(s, i)
		case "protip":
			b.tipCommand(s, i)
		}
	case discordgo.InteractionMessageComponent:
		b.tipButton(s, i)
	}
}

func (b *bot) whitelistCommand(s *discordgo.Session, i *discordgo.InteractionCreate) {
	user := i.User
	if i.Member != nil {
		user = i.Member.User
	}
	options := i.ApplicationCommandData().Options
	if user == nil || len(options) == 0 {
		return
	}

	err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{Flags: discordgo.MessageFlagsEphemeral},
	})
	if err != nil {
		log.Printf("bot: cannot acknowledge: %v", err)
		return
	}

	reply, skin, name := b.whitelist(user.ID, options[0].StringValue())
	if name != "" && i.Member != nil && i.Member.Nick != name {
		if err := s.GuildMemberNickname(i.GuildID, user.ID, name); err != nil {
			log.Printf("bot: cannot rename %s to %s: %v", user.ID, name, err)
			reply += " I could not change your nickname here to match, so set it yourself."
		}
	}
	if name != "" && b.role != "" && i.GuildID != "" {
		if err := s.GuildMemberRoleAdd(i.GuildID, user.ID, b.role); err != nil {
			log.Printf("bot: cannot give %s the whitelisted role: %v", user.ID, err)
			reply += " I could not give you the whitelisted role, so ask an admin for it."
		}
	}
	edit := &discordgo.WebhookEdit{Content: &reply}
	if skin != "" {
		edit.Embeds = &[]*discordgo.MessageEmbed{{Image: &discordgo.MessageEmbedImage{URL: skin}}}
	}
	if _, err := s.InteractionResponseEdit(i.Interaction, edit); err != nil {
		log.Printf("bot: cannot reply: %v", err)
	}
}

func (b *bot) whitelist(discordID, username string) (reply, skin, name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	account, err := lookup(ctx, username)
	if errors.Is(err, errNoSuchPlayer) {
		return fmt.Sprintf("There is no Minecraft account named `%s`.", username), "", ""
	}
	if err != nil {
		log.Printf("bot: lookup of %q failed: %v", username, err)
		return "Mojang's account lookup is not answering right now. Try again in a minute.", "", ""
	}

	result, err := b.store.claim(discordID, account)
	if errors.Is(err, errTaken) {
		return fmt.Sprintf("`%s` was already whitelisted by someone else.", account.Name), "", ""
	}
	if err != nil {
		log.Printf("bot: whitelisting %s for %s failed: %v", account.Name, discordID, err)
		return "Something went wrong while saving the whitelist.", "", ""
	}
	log.Printf("bot: %s whitelisted %s (%s)", discordID, account.Name, account.UUID)
	b.reload()

	join := "Join the server"
	if b.address != "" {
		join = fmt.Sprintf("Join `%s`", b.address)
	}
	hint := join + ". If it is asleep you land in the parkour lobby and get moved over as soon as it is up."
	skin = b.skins + "/fullbody/" + account.UUID
	switch {
	case result.replaced != nil:
		return fmt.Sprintf("`%s` is now whitelisted and `%s` was removed, because each Discord account gets one. %s", account.Name, result.replaced.Name, hint), skin, account.Name
	case !result.changed:
		return fmt.Sprintf("`%s` is already whitelisted for you. %s", account.Name, hint), skin, account.Name
	default:
		return fmt.Sprintf("`%s` is now whitelisted. %s", account.Name, hint), skin, account.Name
	}
}

func (b *bot) reload() {
	target, err := rcon.FromProperties(b.properties)
	if err != nil {
		log.Printf("bot: %v", err)
		return
	}
	if _, err := target.Exec("whitelist reload", 5*time.Second); err == nil {
		log.Print("bot: the server reloaded its whitelist")
	}
}
