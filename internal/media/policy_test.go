package media

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlan(t *testing.T) {
	const yt = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
	cases := []struct {
		name, in, want string
	}{
		{"youtube watch", "https://www.youtube.com/watch?v=dQw4w9WgXcQ", yt},
		{"youtube music", "https://music.youtube.com/watch?v=dQw4w9WgXcQ&si=abc", yt},
		{"mobile and http", "http://m.youtube.com/watch?v=dQw4w9WgXcQ", yt},
		{"playlist params dropped", "https://www.youtube.com/watch?v=dQw4w9WgXcQ&list=PLxyz&index=3", yt},
		{"short link", "https://youtu.be/dQw4w9WgXcQ?t=42", yt},
		{"uppercase host", "https://WWW.YouTube.com/watch?v=dQw4w9WgXcQ", yt},

		{"playlist page", "https://www.youtube.com/playlist?list=PLxyz", ""},
		{"watch without id", "https://www.youtube.com/watch", ""},
		{"id wrong length", "https://www.youtube.com/watch?v=short", ""},
		{"id with junk", "https://www.youtube.com/watch?v=dQw4w9WgX;Q", ""},
		{"channel", "https://www.youtube.com/@someone", ""},
		{"shorts unsupported", "https://www.youtube.com/shorts/dQw4w9WgXcQ", ""},
		{"youtu.be nested", "https://youtu.be/a/dQw4w9WgXcQ", ""},

		{"soundcloud track", "https://soundcloud.com/some-artist/a_track.v2?utm_source=x", "https://soundcloud.com/some-artist/a_track.v2"},
		{"soundcloud www", "https://www.soundcloud.com/a/b/", "https://soundcloud.com/a/b"},
		{"soundcloud profile", "https://soundcloud.com/some-artist", ""},
		{"soundcloud set", "https://soundcloud.com/some-artist/sets/an-album", ""},
		{"soundcloud dots", "https://soundcloud.com/../b", ""},
		{"soundcloud encoded", "https://soundcloud.com/a/b%20c", ""},

		{"bandcamp track", "https://artist-1.bandcamp.com/track/a-song?from=embed", "https://artist-1.bandcamp.com/track/a-song"},
		{"bandcamp album", "https://artist.bandcamp.com/album/an-album", ""},
		{"bandcamp apex", "https://bandcamp.com/track/a-song", ""},
		{"bandcamp bad subdomain", "https://a_b.bandcamp.com/track/x", ""},
		{"bandcamp nested subdomain", "https://x.y.bandcamp.com/track/x", ""},

		{"lookalike suffix", "https://youtube.com.evil.net/watch?v=dQw4w9WgXcQ", ""},
		{"lookalike prefix", "https://evil-youtube.com/watch?v=dQw4w9WgXcQ", ""},
		{"lookalike bandcamp", "https://artist.bandcamp.com.evil.net/track/x", ""},
		{"lan address", "http://192.168.1.5/watch?v=dQw4w9WgXcQ", ""},
		{"localhost", "http://localhost:8080/track", ""},
		{"userinfo", "https://user:pw@www.youtube.com/watch?v=dQw4w9WgXcQ", ""},
		{"spotify", "https://open.spotify.com/track/abc", ""},
		{"qobuz", "https://play.qobuz.com/track/1", ""},
		{"file scheme", "file:///etc/passwd", ""},
		{"option-like", "--exec=id", ""},
		{"empty", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := Plan(c.in)
			require.Equal(t, c.want != "", ok)
			require.Equal(t, c.want, got)
		})
	}
}
