package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/phmotad/fireguild/internal/gitevents"
)

// Git webhooks of an organization: merged pull requests become memory.
func init() {
	commands["webhooks enable"] = func(e *env) error {
		if err := e.need("org", "provider"); err != nil {
			return err
		}
		sec, err := e.hub.Git.Enable(context.Background(), e.s("org"), e.s("provider"), e.actor)
		if err != nil {
			return err
		}
		e.record(e.s("org"), "git.hook.secret", e.s("provider"), nil)
		fmt.Fprintf(e.out, "Webhook of %s is on. In the provider:\n\n  address: %s/webhooks/%s/%s\n  secret:  %s\n\n%s\nThe secret is not shown again; run this again for a new one.\n",
			e.s("provider"), e.hub.Config.PublicURL, e.s("org"), e.s("provider"), sec, gitevents.Setup[e.s("provider")])
		return nil
	}
	commands["webhooks token"] = func(e *env) error {
		if err := e.need("org", "provider"); err != nil {
			return err
		}
		token := ""
		if v := e.s("key-env"); v != "" {
			if token = strings.TrimSpace(os.Getenv(v)); token == "" {
				return fmt.Errorf("$%s is empty", v)
			}
		}
		if err := e.hub.Git.SetToken(context.Background(), e.s("org"), e.s("provider"), token, e.actor); err != nil {
			return err
		}
		e.record(e.s("org"), "git.hook.token", e.s("provider"), map[string]any{"set": token != ""})
		return nil
	}
	commands["webhooks disable"] = func(e *env) error {
		if err := e.need("org", "provider"); err != nil {
			return err
		}
		if err := e.hub.Git.Disable(context.Background(), e.s("org"), e.s("provider")); err != nil {
			return err
		}
		e.record(e.s("org"), "git.hook.remove", e.s("provider"), nil)
		return nil
	}
	commands["webhooks list"] = func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		hooks, err := e.hub.Git.Hooks(context.Background(), e.s("org"))
		if err != nil {
			return err
		}
		return e.print(hooks)
	}
	commands["webhooks deliveries"] = func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		list, err := e.hub.Git.Deliveries(context.Background(), e.s("org"), 50)
		if err != nil {
			return err
		}
		return e.print(list)
	}
	commands["webhooks retry"] = func(e *env) error {
		if err := e.need("org", "id"); err != nil {
			return err
		}
		id, err := strconv.ParseInt(e.s("id"), 10, 64)
		if err != nil {
			return fmt.Errorf("-id is the delivery's number")
		}
		if err := e.hub.Git.Retry(context.Background(), e.s("org"), id); err != nil {
			return err
		}
		e.record(e.s("org"), "git.delivery.retry", e.s("id"), nil)
		return nil
	}
}
