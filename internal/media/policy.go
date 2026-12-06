// Package media downloads the audio of submitted songs so they can be played
// back during voting. Downloading is optional (DESIGN.md §5.5 describes link
// matching in the same spirit): the app works without it, and every step here
// is a convenience on top of the listening link the player submitted.
package media

import (
	"net/url"
	"regexp"
	"strings"
)

var (
	youtubeID      = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	pathSegment    = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	bandcampSub    = regexp.MustCompile(`^[a-z0-9-]+$`)
	bandcampSlug   = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	youtubeHosts   = map[string]bool{"youtube.com": true, "www.youtube.com": true, "m.youtube.com": true, "music.youtube.com": true}
	soundcloudHost = map[string]bool{"soundcloud.com": true, "www.soundcloud.com": true}
)

// Plan decides whether a submission's link may be downloaded and returns the
// canonical URL to hand to yt-dlp. Players may paste any http(s) link, including
// ones that point at machines on the private network, so nothing is fetched
// unless it is a single track on a service we expect. The URL is rebuilt from
// validated parts, which also drops playlist and tracking parameters.
func Plan(raw string) (canonical string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Opaque != "" {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	segments := pathSegments(u.Path)

	switch {
	case youtubeHosts[host]:
		if len(segments) == 1 && segments[0] == "watch" && youtubeID.MatchString(u.Query().Get("v")) {
			return "https://www.youtube.com/watch?v=" + u.Query().Get("v"), true
		}
	case host == "youtu.be":
		if len(segments) == 1 && youtubeID.MatchString(segments[0]) {
			return "https://www.youtube.com/watch?v=" + segments[0], true
		}
	case soundcloudHost[host]:
		// A track is /<user>/<track>. Sets, albums and profiles are other shapes
		// or are refused by the yt-dlp extractor list.
		if len(segments) == 2 && validSegment(segments[0]) && validSegment(segments[1]) {
			return "https://soundcloud.com/" + segments[0] + "/" + segments[1], true
		}
	case strings.HasSuffix(host, ".bandcamp.com"):
		sub := strings.TrimSuffix(host, ".bandcamp.com")
		if bandcampSub.MatchString(sub) && len(segments) == 2 && segments[0] == "track" && bandcampSlug.MatchString(segments[1]) {
			return "https://" + sub + ".bandcamp.com/track/" + segments[1], true
		}
	}
	return "", false
}

// pathSegments splits a URL path into its segments, ignoring a trailing slash.
// An empty segment elsewhere (a//b) yields a segment that never validates.
func pathSegments(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

func validSegment(s string) bool {
	return pathSegment.MatchString(s) && strings.Trim(s, ".") != ""
}
