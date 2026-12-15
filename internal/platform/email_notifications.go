package platform

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"net/mail"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/notifications"
	"github.com/urmzd/humagen/pkg/prefs"
	"github.com/urmzd/humagen/pkg/threads"
)

// MaxEmailRecipients is the most mailboxes one workspace maps.
const MaxEmailRecipients = 5000

// Email delivery bounds.
const (
	// DefaultEmailWorkers is how many people are sent email at once when
	// EmailConfig.Workers is zero, and MaxEmailWorkers the most it may be.
	DefaultEmailWorkers = 8
	MaxEmailWorkers     = 64
	// emailEvery is how often the leader looks for people with email due.
	emailEvery = 5 * time.Second
	// emailSweepEvery is how long a mapped person may go unchecked: each
	// pass checks a slice of them, so all are checked within it, which
	// catches what no inbox change announces (a snooze that ended) and a
	// change notice that was missed.
	emailSweepEvery = 15 * time.Minute
	// emailClaim is how long a process holds a person it sends to.
	emailClaim = 5 * time.Minute
	// maxEmailWakes is the most changed messages kept for a workspace
	// between passes; past it, the next pass checks everyone mapped there.
	maxEmailWakes = 4096
	// emailWakeAllEvery is how often a change no one person is named for
	// (a message to a role, a project or everyone, outside a private
	// session) may check everyone mapped in its workspace.
	emailWakeAllEvery = time.Minute
)

type EmailConfig struct {
	Sender    notifications.EmailSender
	PublicURL string
	// Recipients is an operator-owned tenant -> subject -> mailbox mapping.
	// Delivery still needs the subject's current standing policy and project access.
	Recipients map[string]map[string]string
	// Workers is how many people are sent email at once. Zero is
	// DefaultEmailWorkers.
	Workers int
}

type emailRecipient struct{ tenant, subject, address string }

func emailRecipients(cfg *EmailConfig) []emailRecipient {
	out := []emailRecipient{}
	if cfg != nil {
		for tenant, people := range cfg.Recipients {
			for subject, address := range people {
				out = append(out, emailRecipient{tenant, subject, address})
			}
		}
	}
	slices.SortFunc(out, func(a, b emailRecipient) int {
		if n := strings.Compare(a.tenant, b.tenant); n != 0 {
			return n
		}
		return strings.Compare(a.subject, b.subject)
	})
	return out
}
func validateEmail(cfg *EmailConfig) error {
	if cfg == nil {
		return nil
	}
	u, err := url.Parse(cfg.PublicURL)
	if cfg.Sender == nil || err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("platform: email needs a sender and an absolute public HTTP(S) URL")
	}
	if cfg.Workers < 0 || cfg.Workers > MaxEmailWorkers {
		return fmt.Errorf("platform: email workers are 1 to %d", MaxEmailWorkers)
	}
	for _, people := range cfg.Recipients {
		if len(people) > MaxEmailRecipients {
			return errors.New("platform: too many email recipients")
		}
	}
	for _, r := range emailRecipients(cfg) {
		if r.tenant == "" || r.subject == "" || len(r.tenant) > 256 || len(r.subject) > 512 || strings.ContainsAny(r.tenant+r.subject+r.address, "\x00\r\n") {
			return errors.New("platform: invalid email recipient mapping")
		}
		if _, err := mail.ParseAddress(r.address); err != nil {
			return errors.New("platform: invalid email recipient mailbox")
		}
	}
	return nil
}

// EmailAvailable discloses only whether this human has a configured delivery
// target and standing permissions. It never returns someone else's mailbox.
func (p *Platform) EmailAvailable(who auth.Principal) bool {
	if p.cfg.Email == nil || who.Kind != auth.User || who.Subject == "" || p.cfg.Email.Recipients[who.Tenant][who.Subject] == "" {
		return false
	}
	return len(p.byPolicy(who.Tenant, who.Subject).Granted()) > 0
}

// emailWakes is what the inbox's notices said changed since the email
// worker last looked, by workspace: the messages, or, past maxEmailWakes,
// that everyone mapped there is to be checked.
type emailWakes struct {
	mu  sync.Mutex
	ids map[string]map[string]bool
	all map[string]bool
}

func (w *emailWakes) add(tenant, id string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.all[tenant] {
		return
	}
	if len(w.ids[tenant]) >= maxEmailWakes {
		w.all[tenant] = true
		delete(w.ids, tenant)
		return
	}
	if w.ids[tenant] == nil {
		w.ids[tenant] = map[string]bool{}
	}
	w.ids[tenant][id] = true
}

// take returns what was collected and starts again.
func (w *emailWakes) take() (map[string][]string, map[string]bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	ids := make(map[string][]string, len(w.ids))
	for tenant, set := range w.ids {
		for id := range set {
			ids[tenant] = append(ids[tenant], id)
		}
		slices.Sort(ids[tenant])
	}
	all := w.all
	w.ids, w.all = map[string]map[string]bool{}, map[string]bool{}
	return ids, all
}

// watchEmail collects the inbox's notices of every workspace that maps a
// mailbox, in every process, so the leader's next pass checks the people a
// change may concern (wakeEmail). Another process's collection is bounded
// and never read.
func (p *Platform) watchEmail() {
	p.emailWakes = &emailWakes{ids: map[string]map[string]bool{}, all: map[string]bool{}}
	p.emailAllAt, p.emailAllPending = map[string]time.Time{}, map[string]bool{}
	p.emailOwner = "email-" + rand.Text()
	if p.cfg.Email == nil {
		return
	}
	for tenant := range p.cfg.Email.Recipients {
		notices, stop := p.Inbox.Watch(tenant)
		done := make(chan struct{})
		go func() {
			for {
				select {
				case n := <-notices:
					p.emailWakes.add(tenant, n.ID)
				case <-done:
					return
				}
			}
		}()
		p.closers = append(p.closers, func() error {
			stop()
			close(done)
			return nil
		})
	}
}

// emailAudience is who a message may be for among those mapped: the people
// it names; for one to nobody in particular in a private session, the
// people in that session; or everyone, when it is addressed to a role, a
// project or nobody in particular elsewhere. Whether each may read it is
// their poll's to decide; this only picks whom to check.
func (p *Platform) emailAudience(tenant string, m inbox.Message) ([]string, bool) {
	if m.To != "" {
		return []string{m.To}, false
	}
	if len(m.Audience) == 0 {
		if m.Source.Thread == "" {
			return nil, true
		}
		th, err := p.Threads.Get(tenant, m.Source.Thread)
		if err != nil || th.Visibility != threads.Private {
			return nil, true
		}
		out := []string{th.CreatedBy}
		for _, part := range th.Participants {
			if part.Kind == threads.Person {
				out = append(out, part.Name)
			}
		}
		return out, false
	}
	out := make([]string, 0, len(m.Audience))
	for _, a := range m.Audience {
		if strings.HasPrefix(a, "role:") || strings.HasPrefix(a, "project:") || strings.HasPrefix(a, "owners:") {
			return nil, true
		}
		out = append(out, a)
	}
	return out, false
}

// wakeEmail marks due, in the shared due index, the mapped people the
// changed messages may concern, and a slice of every mapped person in turn
// (emailSweepEvery), so a pass sends to whoever has email due and never
// checks everyone.
func (p *Platform) wakeEmail(now time.Time) error {
	ids, all := p.emailWakes.take()
	var errs []error
	for tenant, people := range p.cfg.Email.Recipients {
		wake := []string{}
		everyone := all[tenant] || p.emailAllPending[tenant]
		if !all[tenant] && len(ids[tenant]) > 0 {
			msgs, err := p.Inbox.ByIDs(tenant, ids[tenant])
			if err != nil {
				errs = append(errs, err)
				everyone = true
			}
			for _, m := range msgs {
				named, all := p.emailAudience(tenant, m)
				everyone = everyone || all
				for _, subject := range named {
					if people[subject] != "" {
						wake = append(wake, subject)
					}
				}
			}
		}
		// Everyone mapped is checked for such a change at most once a
		// minute; a change in between waits for that check.
		if everyone {
			if now.Sub(p.emailAllAt[tenant]) >= emailWakeAllEvery {
				for subject := range people {
					wake = append(wake, subject)
				}
				p.emailAllAt[tenant] = now
				delete(p.emailAllPending, tenant)
			} else {
				p.emailAllPending[tenant] = true
			}
		}
		if len(wake) > 0 {
			if err := p.EmailNotifications.Wake(tenant, wake, now); err != nil {
				errs = append(errs, err)
			}
		}
	}
	// The sweep: each pass a slice of everyone mapped, in turn.
	everyone := emailRecipients(p.cfg.Email)
	if n := len(everyone); n > 0 {
		slice := max(1, (n*int(emailEvery/time.Second)+int(emailSweepEvery/time.Second)-1)/int(emailSweepEvery/time.Second))
		if !p.emailSwept {
			slice, p.emailSwept = n, true
		}
		byTenant := map[string][]string{}
		for range min(slice, n) {
			r := everyone[p.emailCursor%n]
			p.emailCursor = (p.emailCursor + 1) % n
			byTenant[r.tenant] = append(byTenant[r.tenant], r.subject)
		}
		for tenant, subjects := range byTenant {
			if err := p.EmailNotifications.Wake(tenant, subjects, now); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// DeliverEmailNotifications sends the email that is due: to each mapped
// person with email work in the due index (wakeEmail), at most
// EmailConfig.Workers at once, whatever how many are mapped. A person is
// claimed in the shared state while their email is sent, so two processes
// never send to one person at once, and released with their next due time.
// Queue identities survive replay; SMTP failures remain unacknowledged and
// due. Stable Message-ID permits relay deduplication after a crash.
func (p *Platform) DeliverEmailNotifications(ctx context.Context) (int, error) {
	p.emailMu.Lock()
	defer p.emailMu.Unlock()
	if p.cfg.Email == nil || len(p.cfg.Email.Recipients) == 0 {
		return 0, nil
	}
	now := p.now()
	var errs []error
	if err := p.wakeEmail(now); err != nil {
		errs = append(errs, err)
	}
	jobs := []emailRecipient{}
	for _, tenant := range slices.Sorted(maps.Keys(p.cfg.Email.Recipients)) {
		people := p.cfg.Email.Recipients[tenant]
		due, err := p.EmailNotifications.Due(tenant, now)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, subject := range due {
			if address := people[subject]; address != "" {
				jobs = append(jobs, emailRecipient{tenant, subject, address})
				continue
			}
			// No longer mapped: nothing is due for them.
			if err := p.EmailNotifications.Release(tenant, subject, p.emailOwner, now, true); err != nil {
				errs = append(errs, err)
			}
		}
	}
	workers := p.cfg.Email.Workers
	if workers == 0 {
		workers = DefaultEmailWorkers
	}
	var mu sync.Mutex
	sent := 0
	queue := make(chan emailRecipient)
	var wg sync.WaitGroup
	for range min(workers, len(jobs)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := range queue {
				n, err := p.emailOne(ctx, r)
				mu.Lock()
				sent += n
				if err != nil {
					errs = append(errs, err)
				}
				mu.Unlock()
			}
		}()
	}
	for _, r := range jobs {
		if ctx.Err() != nil {
			break
		}
		queue <- r
	}
	close(queue)
	wg.Wait()
	if ctx.Err() != nil {
		errs = append(errs, ctx.Err())
	}
	return sent, errors.Join(errs...)
}

// emailOne sends one person the email due to them, under a claim, and
// releases them with when they are next due.
func (p *Platform) emailOne(ctx context.Context, r emailRecipient) (int, error) {
	now := p.now()
	claimed, err := p.EmailNotifications.Claim(r.tenant, r.subject, p.emailOwner, now, emailClaim)
	if err != nil || !claimed {
		return 0, err
	}
	sent, forget, err := p.sendEmail(ctx, r)
	if rerr := p.EmailNotifications.Release(r.tenant, r.subject, p.emailOwner, p.now(), forget && err == nil); rerr != nil {
		err = errors.Join(err, rerr)
	}
	return sent, err
}

// sendEmail sends one person each delivery their email queue holds now. It
// reports whether the person may not be sent email at all (forget).
func (p *Platform) sendEmail(ctx context.Context, r emailRecipient) (int, bool, error) {
	who := p.emailReader(r.tenant, r.subject)
	own, err := p.Prefs.Get(r.tenant, r.subject)
	if err != nil {
		return 0, false, err
	}
	if !p.EmailAvailable(who) || !own.Personal.Email {
		return 0, true, nil
	}
	if err := p.EmailNotifications.RecheckEmailPolicy(r.tenant, r.subject, own.Personal, p.now()); err != nil {
		return 0, false, err
	}
	queue, err := p.notificationsFor(who, p.EmailNotifications)
	if err != nil {
		return 0, false, err
	}
	sent := 0
	for _, delivery := range queue {
		if ctx.Err() != nil {
			return sent, false, ctx.Err()
		}
		fresh := p.emailReader(r.tenant, r.subject)
		current, err := p.Prefs.Get(r.tenant, r.subject)
		if err != nil {
			return sent, false, err
		}
		if !p.EmailAvailable(fresh) || !current.Personal.Email {
			break
		}
		dispatch := current.Personal
		if !notifications.QuietUntil(dispatch, p.now()).IsZero() {
			continue
		}
		reader := p.inboxReader(p.Projects.Tree(r.tenant), fresh)
		// The delivery's messages and the session alerts they stand
		// for are read together, never every alert of the workspace.
		ids := make([]string, 0, len(delivery.Items))
		for _, item := range delivery.Items {
			ids = append(ids, item.Inbox)
		}
		msgs, err := p.Inbox.GetManyAs(r.tenant, ids, reader, nil)
		if err != nil {
			return sent, false, err
		}
		att := newAttention()
		read := make([]inbox.Message, 0, len(msgs))
		for _, m := range msgs {
			read = append(read, m)
		}
		if err := p.attend(r.tenant, read, att); err != nil {
			return sent, false, err
		}
		visible := func(id string) bool {
			m, ok := msgs[id]
			if !ok {
				var err error
				if m, err = p.Inbox.GetAs(r.tenant, id, reader); err != nil {
					return false
				}
				msgs[id] = m
				if err := p.attend(r.tenant, []inbox.Message{m}, att); err != nil {
					return false
				}
			}
			kind, allowed := p.attentionPolicy(p.Seer(fresh), fresh, m, p.now(), att)
			mode := dispatch.NotificationDelivery(kind, p.now())
			return allowed && mode != prefs.Off && (mode != prefs.Digest || delivery.Mode != prefs.Immediate)
		}
		count := 0
		for _, item := range delivery.Items {
			if visible(item.Inbox) {
				count++
			}
		}
		if count == 0 {
			continue
		}
		w := p.wording(r.tenant)
		message := notifications.EmailMessage{ID: delivery.ID, To: r.address, Subject: w.EmailSubject, Body: fmt.Sprintf("%s\n\n%s/alerts\n\n%s", emailIntro(w, count), strings.TrimRight(p.cfg.Email.PublicURL, "/"), w.EmailFooter)}
		if err := p.cfg.Email.Sender.Send(ctx, message); err != nil {
			return sent, false, err
		}
		sent++
		if err := p.EmailNotifications.Ack(r.tenant, r.subject, delivery.ID, visible); err != nil {
			return sent, false, err
		}
	}
	return sent, false, nil
}
func (p *Platform) runEmailNotifications(ctx context.Context) error {
	if p.cfg.Email == nil {
		return nil
	}
	tick := time.NewTicker(emailEvery)
	defer tick.Stop()
	for {
		if _, err := p.DeliverEmailNotifications(ctx); err != nil && ctx.Err() == nil {
			p.log.Warn("email notification delivery failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

func emailIntro(w Wording, count int) string {
	if count == 1 {
		return w.EmailSingle
	}
	return strings.ReplaceAll(w.EmailMultiple, "{count}", fmt.Sprint(count))
}

// Attribute exceptional reads to this worker, while preserving Seer’s own
// membership-first and fail-closed governance rule.
func (p *Platform) emailReader(tenant, subject string) auth.Principal {
	who := p.byPolicy(tenant, subject)
	reader := who
	seen := map[[2]string]bool{}
	reader.AuditRead = func(actor, project, thread string) bool {
		if actor != subject {
			return false
		}
		at := Place{Project: project, Thread: thread}
		key := [2]string{project, thread}
		if allowed, ok := seen[key]; ok {
			return allowed
		}
		if len(seen) >= 1000 {
			return false
		}
		allowed := p.recordRead(who, at, "worker:email-notifications")
		seen[key] = allowed
		return allowed
	}
	return reader
}
