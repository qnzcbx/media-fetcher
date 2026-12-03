package bluesky

import (
	"net/url"
	"regexp"
	"strings"

	"media-fetcher/core/extractor"
)

const postCollection = "app.bsky.feed.post"

var (
	domainPattern = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	plcPattern    = regexp.MustCompile(`^did:plc:[a-z2-7]{24}$`)
	rkeyPattern   = regexp.MustCompile(`^[A-Za-z0-9._~:-]{1,512}$`)
	blobPattern   = regexp.MustCompile(`^bafkrei[a-z2-7]{52}$`)
	itemPattern   = regexp.MustCompile(`^([1-9]|1[0-9]|20)-bafkrei[a-z2-7]{52}$`)
	gifPattern    = regexp.MustCompile(`^1-gif-[a-f0-9]{64}$`)
)

type target struct{ actor, key string }

func validDomain(host string) bool {
	return len(host) <= 253 && domainPattern.MatchString(host) && !strings.HasSuffix(host, ".arpa")
}

func validDID(did string) bool {
	return plcPattern.MatchString(did) ||
		strings.HasPrefix(did, "did:web:") && validDomain(strings.TrimPrefix(did, "did:web:"))
}

func parseURL(raw string) (target, error) {
	raw = strings.TrimSpace(raw)
	var actor, key string
	if rest, ok := strings.CutPrefix(raw, "at://"); ok {
		// net/url 把 DID 中的冒号当作端口分隔符，因此直接解析固定的 AT URI 结构。
		if parts := strings.Split(rest, "/"); len(parts) == 3 && parts[1] == postCollection {
			actor, key = parts[0], parts[2]
		}
	} else if u, err := url.Parse(raw); err == nil && u.Scheme == "https" &&
		strings.EqualFold(u.Host, "bsky.app") && u.User == nil {
		if parts := strings.Split(strings.TrimSuffix(u.Path, "/"), "/"); len(parts) == 5 &&
			parts[1] == "profile" && parts[3] == "post" {
			actor, key = parts[2], parts[4]
		}
	}
	if (!validDID(actor) && !validDomain(strings.ToLower(actor))) || !rkeyPattern.MatchString(key) ||
		key == "." || key == ".." {
		return target{}, extractor.ErrInvalidURL
	}
	if !validDID(actor) {
		actor = strings.ToLower(actor)
	}
	return target{actor, key}, nil
}

func (t target) uri() string  { return "at://" + t.actor + "/" + postCollection + "/" + t.key }
func (t target) link() string { return "https://bsky.app/profile/" + t.actor + "/post/" + t.key }

func CleanSource(raw string) string {
	t, err := parseURL(raw)
	if err != nil {
		return ""
	}
	return t.link()
}

func ValidSelection(postID, mediaID, key string) bool {
	t, err := parseURL(postID)
	return err == nil && validDID(t.actor) && postID == t.uri() &&
		(itemPattern.MatchString(mediaID) && (key == mediaID+":blob" || key == mediaID+":cdn") ||
			gifPattern.MatchString(mediaID) && key == mediaID+":gif")
}
