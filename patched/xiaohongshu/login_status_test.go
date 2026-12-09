package xiaohongshu

import "testing"

func TestLoginPageKind(t *testing.T) {
	tests := []struct {
		name string
		page loginStatusSnapshot
		want string
	}{
		{"redirect is not logged out", loginStatusSnapshot{URL: "https://www.rednote.com/explore", Guest: true}, "REDNOTE_REDIRECT"},
		{"error page before login signals", loginStatusSnapshot{URL: "https://www.rednote.com/website-login/error?secret=not-logged", LoggedIn: true}, "UPSTREAM_LOGIN_ERROR"},
		{"verification before sidebar", loginStatusSnapshot{URL: "https://www.xiaohongshu.com/web-site-login/captcha", Sidebar: true}, "RISK_CONTROL"},
		{"login state", loginStatusSnapshot{URL: loginStatusURL, LoggedIn: true}, "LOGGED_IN"},
		{"guest sidebar is not an account", loginStatusSnapshot{URL: loginStatusURL, Sidebar: true, Guest: true}, "LOGGED_OUT"},
		{"QR", loginStatusSnapshot{URL: loginStatusURL, QR: true}, "LOGGED_OUT"},
		{"sidebar fallback", loginStatusSnapshot{URL: loginStatusURL, Sidebar: true}, "LOGGED_IN"},
		{"missing markers", loginStatusSnapshot{URL: loginStatusURL}, "PAGE_NOT_READY"},
		{"unexpected host", loginStatusSnapshot{URL: "https://xiaohongshu.com.example.org/explore", LoggedIn: true}, "UNEXPECTED_SITE"},
		{"nonweb target", loginStatusSnapshot{URL: "about:blank"}, "PAGE_NOT_READY"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := loginPageKind(tt.page); got != tt.want {
				t.Fatalf("got %s, want %s", got, tt.want)
			}
		})
	}
}
