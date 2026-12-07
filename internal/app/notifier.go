package app

import (
	"context"

	"gopensieve/internal/i18n"
	"gopensieve/internal/mail"
)

// notifier renders mails from the translation catalogs (mail.<kind>.*) and
// sends them via SMTP in the recipient's language.
type notifier struct {
	sender   mail.Sender
	bundle   *i18n.Bundle
	fallback string
	base     string
}

func (n *notifier) Configured() bool { return n.sender.Configured() }

func (n *notifier) Notify(ctx context.Context, kind, to, locale string, vars map[string]string) error {
	if !n.bundle.Has(locale) {
		locale = n.fallback
	}
	L := n.bundle.Localizer(locale)
	args := make([]any, 0, 2*len(vars)+2)
	for k, v := range vars {
		if k == "role" {
			v = L.T("role." + v)
		}
		args = append(args, k, v)
	}
	args = append(args, "base", n.base)
	body := L.T("mail."+kind+".body", args...) + "\n\n" + L.T("mail.footer", args...)
	return n.sender.Send(ctx, mail.Message{To: to, Subject: L.T("mail."+kind+".subject", args...), Text: body})
}
