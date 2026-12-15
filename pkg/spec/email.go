package spec

import (
	"errors"
	"github.com/urmzd/humagen/pkg/notifications"
	"net/mail"
	"strings"
)

type NotificationSettings struct {
	Email *NotificationEmail `json:"email,omitempty"`
}
type NotificationEmail struct {
	Address  string `json:"address"`
	From     string `json:"from"`
	Username string `json:"username,omitempty"`
	Password *Ref   `json:"password,omitempty"`
	TLS      string `json:"tls,omitempty"`
	// Workers is how many people the leader sends email to at once. Zero
	// is 8; at most 64.
	Workers    int                          `json:"workers,omitempty"`
	Recipients map[string]map[string]string `json:"recipients"`
}

func (s NotificationSettings) check() error {
	if s.Email == nil {
		return nil
	}
	e := s.Email
	password := ""
	if e.Password.Set() {
		password = "configured-reference"
	}
	if _, err := notifications.NewSMTP(notifications.SMTPConfig{Address: e.Address, From: e.From, Username: e.Username, Password: password, TLS: e.TLS}); err != nil {
		return err
	}
	if e.Workers < 0 || e.Workers > 64 {
		return errors.New("system: notifications.email.workers is 1 to 64")
	}
	for tenant, people := range e.Recipients {
		if len(people) > 5000 {
			return errors.New("system: a workspace maps at most 5000 notification email recipients")
		}
		for subject, address := range people {
			if tenant == "" || subject == "" || len(tenant) > 256 || len(subject) > 512 || strings.ContainsAny(tenant+subject+address, "\x00\r\n") {
				return errors.New("system: invalid notification email recipient mapping")
			}
			if _, err := mail.ParseAddress(address); err != nil {
				return errors.New("system: invalid notification email mailbox")
			}
		}
	}
	return nil
}
