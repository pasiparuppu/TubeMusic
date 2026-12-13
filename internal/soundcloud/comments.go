package soundcloud

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"bitchord/internal/music"
)

// Comments are read from api-v2; their likes are counted and given through
// SoundCloud's GraphQL, as the web player does.

const (
	reactionType = "sc:interactiontype:reaction"
	likeValue    = "sc:interactiontypevalue:like"
)

const countLikes = `query UserInteractions($parentUrn: String!, $interactionTypeUrn: String!, $targetUrns: [String!]!) {
  user: userInteractions(parentUrn: $parentUrn, interactionTypeUrn: $interactionTypeUrn, targetUrns: $targetUrns) {
    interactionCounts { count interactionTypeValueUrn }
    targetUrn
    userInteraction
  }
}`

const upsertLike = `mutation UpsertInteraction($input: InteractionInput!) {
  upsertInteraction(input: $input) { targetUrn }
}`

const removeLike = `mutation RemoveInteraction($input: InteractionInput!) {
  removeInteraction(input: $input)
}`

func toComment(o *object) (music.Comment, bool) {
	text := strings.TrimSpace(o.Body)
	if o.ID == "" || text == "" {
		return music.Comment{}, false
	}
	c := music.Comment{ID: string(o.ID), Text: text}
	if o.User != nil {
		c.Author, c.AvatarURL = o.User.Username, avatar(o.User)
	}
	if t, err := time.Parse(time.RFC3339, o.CreatedAt); err == nil {
		c.Time = t.UnixMilli()
	} else if t, err := time.Parse("2006/01/02 15:04:05 -0700", o.CreatedAt); err == nil {
		c.Time = t.UnixMilli()
	}
	return c, true
}

func (s *Source) Comments(tid string, offset int) (*music.CommentPage, error) {
	if !numeric(tid) {
		return nil, music.ErrUnavailable
	}
	key := "comments:" + tid
	q := url.Values{"threaded": {"1"}, "filter_replies": {"0"}, "sort": {"newest"}, "limit": {"50"}, "linked_partitioning": {"1"}}
	l, err := s.page(key, "tracks/"+tid+"/comments", q, offset)
	if err != nil {
		return nil, err
	}
	page := &music.CommentPage{}
	for i := range l.Collection {
		if c, ok := toComment(&l.Collection[i]); ok {
			page.Comments = append(page.Comments, c)
		}
	}
	page.More = s.more(key, offset, len(page.Comments), l.NextHref)
	if len(page.Comments) > 0 {
		// Without the counts, the comments are still worth showing.
		s.countLikes(tid, page.Comments)
	}
	return page, nil
}

// countLikes fills in how many liked each comment, and whether the listener
// did.
func (s *Source) countLikes(tid string, comments []music.Comment) {
	targets := make([]string, len(comments))
	for i, c := range comments {
		targets[i] = "soundcloud:comments:" + c.ID
	}
	var data struct {
		User []struct {
			TargetURN string `json:"targetUrn"`
			Mine      string `json:"userInteraction"`
			Counts    []struct {
				Count int    `json:"count"`
				Value string `json:"interactionTypeValueUrn"`
			} `json:"interactionCounts"`
		} `json:"user"`
	}
	vars := map[string]any{"parentUrn": "soundcloud:tracks:" + tid, "interactionTypeUrn": reactionType, "targetUrns": targets}
	if s.graphQL("UserInteractions", countLikes, vars, &data) != nil {
		return
	}
	for i := range comments {
		for _, row := range data.User {
			if row.TargetURN != targets[i] {
				continue
			}
			comments[i].Liked = row.Mine == likeValue
			for _, n := range row.Counts {
				if n.Value == likeValue {
					comments[i].Likes = n.Count
				}
			}
		}
	}
}

// graphQL runs an operation of SoundCloud's GraphQL.
func (s *Source) graphQL(name, query string, vars map[string]any, out any) error {
	var res struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	body := map[string]any{"operationName": name, "query": query, "variables": vars}
	if err := s.c.call("POST", s.c.graph, nil, body, &res); err != nil {
		return err
	}
	if len(res.Errors) > 0 {
		return fmt.Errorf("soundcloud: %s: %s", name, res.Errors[0].Message)
	}
	if out == nil || len(res.Data) == 0 {
		return nil
	}
	return json.Unmarshal(res.Data, out)
}

func (s *Source) LikeComment(tid, cid string, on bool) error {
	if _, err := s.user(); err != nil {
		return err
	}
	if !numeric(tid) || !numeric(cid) {
		return music.ErrUnavailable
	}
	input := map[string]any{
		"parentUrn":               "soundcloud:tracks:" + tid,
		"interactionTypeUrn":      reactionType,
		"interactionTypeValueUrn": likeValue,
		"targetUrn":               "soundcloud:comments:" + cid,
	}
	name, query := "UpsertInteraction", upsertLike
	if !on {
		name, query = "RemoveInteraction", removeLike
	}
	return s.graphQL(name, query, map[string]any{"input": input}, nil)
}

// PostComment leaves a comment on the track, at its start, as the web player
// times each.
func (s *Source) PostComment(tid, text string) (*music.Comment, error) {
	if _, err := s.user(); err != nil {
		return nil, err
	}
	if !numeric(tid) {
		return nil, music.ErrUnavailable
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("soundcloud: an empty comment")
	}
	var made object
	form := url.Values{"body": {text}, "timestamp": {"0"}}
	if err := s.c.call("POST", "tracks/"+tid+"/comments", nil, form, &made); err != nil {
		return nil, err
	}
	c, ok := toComment(&made)
	if !ok {
		return nil, errors.New("soundcloud: the comment wasn't made")
	}
	return &c, nil
}
