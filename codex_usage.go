package main

import (
	"cmp"
	"encoding/json"
	"log"
	"time"

	"switchboard/driver"
	"switchboard/host"
)

func (h *Hub) readCodexLimits(on string) {
	set := h.Settings()
	for _, name := range append([]string{""}, accountNamesOf(set.accounts(on))...) {
		if !set.covers(on, name, "codex") {
			continue
		}
		env := set.accountEnv(on, name)
		bin := h.binFor(on, env, "codex")
		if on != "" {
			if p, err := whichOn(on, env, "codex"); err != nil || p == "" {
				continue
			}
		} else if checkBin(h, "codex") != nil {
			return
		}
		lines := []string{
			`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"switchboard","title":"Switchboard","version":"0.1"}}}`,
			`{"method":"initialized"}`,
			`{"id":2,"method":"account/rateLimits/read"}`,
		}
		type limitsReply struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
		}
		line, err := h.oneShot(on, env, []string{bin, "app-server"}, "", lines, 30*time.Second, func(b []byte) bool {
			var r limitsReply
			return json.Unmarshal(b, &r) == nil && r.ID == 2
		})
		key := accountKey(Meta{Provider: "codex", Host: on, Account: name})
		if err != nil {
			log.Printf("codex limits on %s for %s: %v", hostLabel(on), cmp.Or(name, "the default account"), err)
			h.setUsageWhy(key, "could not run codex to read usage: "+host.Redact(err.Error()))
			continue
		}
		var reply limitsReply
		if json.Unmarshal(line, &reply) == nil && reply.Result != nil {
			if l, ok := driver.CodexLimits(reply.Result); ok {
				h.applyLimits(key, l)
			}
		}
	}
}
