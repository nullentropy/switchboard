package main

import (
	"context"
	"encoding/json"
	"errors"
	"unicode/utf8"
)

const searchToolRows = 30

var searchToolDef = map[string]any{"name": "search_sessions", "description": "Find where something was said. Searches the whole conversation of every session, on the wall, in done goals or archived, as find in a session does: the query matches as one phrase, ignoring case, in the user's messages, the agent's replies, errors, tool calls and the start of their output. One JSON row per matching session, newest first, at most 30: id, title, folder, archived when it is, matches, and its newest matches with who said it, when, and the text around it. read_session reads more of one.",
	"inputSchema": obj(map[string]any{
		"query": strProp("The text to find, at least 2 characters."),
	}, "query")}

type searchToolHit struct {
	Who  string `json:"who"`
	At   string `json:"at,omitempty"`
	Text string `json:"text"`
}

type searchToolRow struct {
	ID       string          `json:"id"`
	Title    string          `json:"title"`
	Folder   string          `json:"folder"`
	Archived bool            `json:"archived,omitempty"`
	Matches  int             `json:"matches"`
	Hits     []searchToolHit `json:"hits"`
}

func (m *mcpServer) searchSessions(_ context.Context, args toolArgs) (string, error) {
	needle := searchNeedle(args.str("query"))
	if utf8.RuneCountInString(needle) < findMinRunes {
		return "", errors.New("query needs at least 2 characters")
	}
	h := m.hub
	sessionSearch.buildAll(h, sessionSearch.unbuilt(h.Archived()))
	found := searchSessions(h, needle)
	if len(found) == 0 {
		return "No session's conversation has that text.", nil
	}
	rows := []searchToolRow{}
	for _, s := range found[:min(len(found), searchToolRows)] {
		meta := s.a.meta()
		r := searchToolRow{ID: meta.ID, Title: meta.Title, Folder: searchFolder(meta), Archived: h.isArchived(s.a), Matches: s.total}
		for _, hit := range s.hits {
			t := searchToolHit{Who: hitSpeaker(meta, hit), Text: hit.snip}
			if !hit.at.IsZero() {
				t.At = hit.at.Local().Format("2006-01-02 15:04")
			}
			r.Hits = append(r.Hits, t)
		}
		rows = append(rows, r)
	}
	b, err := json.Marshal(rows)
	return string(b), err
}
