package main

import (
	"log"

	"github.com/bwmarrin/discordgo"
)

func (b *bot) grantAll(s *discordgo.Session) {
	for _, guild := range s.State.Guilds {
		roles, err := s.GuildRoles(guild.ID)
		if err != nil {
			log.Printf("bot: cannot read the roles of %s: %v", guild.ID, err)
			continue
		}
		for _, role := range roles {
			if role.ID != b.role {
				continue
			}
			for member := range b.store.links() {
				if err := s.GuildMemberRoleAdd(guild.ID, member, b.role); err != nil {
					log.Printf("bot: cannot give %s the whitelisted role: %v", member, err)
				}
			}
			return
		}
	}
	log.Printf("bot: role %s is in none of my servers", b.role)
}
