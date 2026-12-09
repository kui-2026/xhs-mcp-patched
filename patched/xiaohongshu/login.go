package xiaohongshu

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/pkg/errors"
	log "github.com/sirupsen/logrus"
)

type LoginAction struct {
	page *rod.Page
}

func NewLogin(page *rod.Page) *LoginAction {
	return &LoginAction{page: page}
}

const loginStatusURL = "https://www.xiaohongshu.com/explore"

func loginStatusEntryURL(entry string) string {
	if strings.EqualFold(strings.TrimSpace(entry), "login") {
		return "https://www.xiaohongshu.com/login"
	}
	return loginStatusURL
}

const loginStatusProbe = `() => {
	const state = window.__INITIAL_STATE__;
	const user = state && state.user;
	const unwrap = (x) => x && typeof x === "object"
		? (x.value !== undefined ? x.value : (x._value !== undefined ? x._value : x)) : x;
	const info = user && unwrap(user.userInfo);
	const loggedIn = user && unwrap(user.loggedIn);
	const app = document.querySelector("#app");
	const qr = document.querySelector(".login-container .qrcode-img");
	const qrVisible = Boolean(qr && qr.getClientRects().length && getComputedStyle(qr).visibility === "visible");
	const hasAccountID = Boolean(info && (unwrap(info.userId) || unwrap(info.user_id)));
	return JSON.stringify({
		url: location.href,
		ready: document.readyState,
		initialState: Boolean(state),
		userState: Boolean(user),
		appMounted: Boolean(app && app.childElementCount),
		userInfoPresent: Boolean(info && typeof info === "object"),
		loginFlagPresent: typeof loggedIn === "boolean",
		guestFlagPresent: Boolean(info && typeof unwrap(info.guest) === "boolean"),
		hasForm: Boolean(document.querySelector("form")),
		hasBodyContent: Boolean(document.body && document.body.children.length),
		loggedIn: Boolean(loggedIn === true || (info && !info.guest && (info.userId || info.user_id))),
		sidebar: Boolean(document.querySelector(".main-container .user .link-wrapper .channel")),
		guest: Boolean(info && info.guest === true),
		qr: Boolean(qr),
		qrVisible,
		accountSession: Boolean(hasAccountID && info && unwrap(info.guest) !== true && loggedIn === true),
	});
}`

type loginStatusSnapshot struct {
	URL               string `json:"url"`
	LoggedIn          bool   `json:"loggedIn"`
	Sidebar           bool   `json:"sidebar"`
	Guest             bool   `json:"guest"`
	QR                bool   `json:"qr"`
	QRVisible         bool   `json:"qrVisible"`
	AccountSession    bool   `json:"accountSession"`
	Ready             string `json:"ready"`
	InitialState      bool   `json:"initialState"`
	UserState         bool   `json:"userState"`
	AppMounted        bool   `json:"appMounted"`
	UserInfoPresent   bool   `json:"userInfoPresent"`
	LoginFlagPresent  bool   `json:"loginFlagPresent"`
	GuestFlagPresent  bool   `json:"guestFlagPresent"`
	HasForm           bool   `json:"hasForm"`
	HasBodyContent    bool   `json:"hasBodyContent"`
}

// Return only allowlisted labels, never raw URLs, query strings, or DOM text.
func (s loginStatusSnapshot) diagnosticLocation() (site, route, ready string) {
	site, route, ready = "none", "unknown", "unknown"
	if u, err := url.Parse(s.URL); err == nil && s.URL != "" {
		switch strings.ToLower(u.Hostname()) {
		case "xiaohongshu.com", "www.xiaohongshu.com":
			site = "xiaohongshu.com"
		case "rednote.com", "www.rednote.com":
			site = "rednote.com"
		default:
			site = "other"
		}
		switch {
		case u.Scheme == "about" && u.Opaque == "blank":
			site, route = "browser", "about:blank"
		case u.Scheme == "chrome-error":
			site, route = "browser", "chrome-error"
		case site == "xiaohongshu.com" || site == "rednote.com":
			switch strings.TrimSuffix(u.Path, "/") {
			case "":
				route = "/"
			case "/login", "/explore", "/website-login/error", "/web-site-login/error":
				route = strings.TrimSuffix(u.Path, "/")
			default:
				if kind := loginPageKind(s); kind == "RISK_CONTROL" {
					route = "verification"
				} else {
					route = "other"
				}
			}
		}
	}
	switch s.Ready {
	case "loading", "interactive", "complete":
		ready = s.Ready
	}
	return
}

// Only return fixed labels; never include URL parameters, page text, or account data.
func loginPageKind(s loginStatusSnapshot) string {
	u, err := url.Parse(s.URL)
	if err != nil || u.Scheme != "https" {
		return "PAGE_NOT_READY"
	}
	host, path := strings.ToLower(u.Hostname()), strings.ToLower(u.Path)
	xhs := host == "www.xiaohongshu.com" || host == "xiaohongshu.com"
	rednote := host == "www.rednote.com" || host == "rednote.com"
	if !xhs && !rednote {
		return "UNEXPECTED_SITE"
	}
	switch {
	case strings.Contains(path, "captcha") || strings.Contains(path, "/verify"):
		return "RISK_CONTROL"
	case strings.HasPrefix(path, "/website-login/error") || strings.HasPrefix(path, "/web-site-login/error"):
		return "UPSTREAM_LOGIN_ERROR"
	case rednote:
		return "REDNOTE_REDIRECT"
	case s.QRVisible:
		return "LOGGED_OUT"
	case (path == "/login" || path == "/login/") && s.AccountSession:
		return "LOGGED_IN"
	case path == "/login" || path == "/login/":
		if s.Guest || s.QR {
			return "LOGGED_OUT"
		}
		return "PAGE_NOT_READY"
	case s.LoggedIn:
		return "LOGGED_IN"
	case s.Guest || s.QR:
		return "LOGGED_OUT"
	case s.Sidebar:
		return "LOGGED_IN"
	default:
		return "PAGE_NOT_READY"
	}
}

func (a *LoginAction) CheckLoginStatus(ctx context.Context) (bool, error) {
	navCtx, cancelNav := context.WithTimeout(ctx, 12*time.Second)
	entryURL := loginStatusEntryURL(os.Getenv("XHS_LOGIN_STATUS_ENTRY"))
	navErr := a.page.Context(navCtx).Navigate(entryURL)
	navTimedOut := navCtx.Err() == context.DeadlineExceeded
	cancelNav()
	if err := ctx.Err(); err != nil {
		return false, err
	}

	// A navigation timeout does not prove that nothing committed. Probe the page
	// in a separate budget and never wait for all subresources to finish.
	probeBudget := 5 * time.Second
	if entryURL != loginStatusURL {
		// The opt-in login page can remain interactive while its UI initializes.
		probeBudget = 20 * time.Second
	}
	probeCtx, cancelProbe := context.WithTimeout(ctx, probeBudget)
	defer cancelProbe()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	loggedOutSeen := false
	var last loginStatusSnapshot
	completedSeen := false
	attempts, snapshots := 0, 0
	for {
		attempts++
		attemptCtx, cancelAttempt := context.WithTimeout(probeCtx, time.Second)
		result, err := a.page.Context(attemptCtx).Eval(loginStatusProbe)
		cancelAttempt()
		if err == nil && result != nil {
			var snap loginStatusSnapshot
			if json.Unmarshal([]byte(result.Value.String()), &snap) == nil {
				last = snap
				completedSeen = completedSeen || snap.Ready == "complete"
				snapshots++
				switch kind := loginPageKind(snap); kind {
				case "LOGGED_IN":
					return true, nil
				case "LOGGED_OUT":
					loggedOutSeen = true
				case "RISK_CONTROL", "UPSTREAM_LOGIN_ERROR", "REDNOTE_REDIRECT", "UNEXPECTED_SITE":
					return false, errors.Errorf("[%s] unexpected page during login status check", kind)
				}
			}
		}
		select {
		case <-probeCtx.Done():
			if err := ctx.Err(); err != nil {
				return false, err
			}
			if loggedOutSeen {
				return false, nil
			}
			site, route, ready := last.diagnosticLocation()
			log.Infof("XHS_LOGIN_DIAG site=%s route=%s ready=%s complete_seen=%t app_mounted=%t form=%t initial_state=%t user_state=%t user_info=%t login_flag=%t guest_flag=%t attempts=%d snapshots=%d navigation_error=%t navigation_timeout=%t",
				site, route, ready, completedSeen, last.AppMounted, last.HasForm, last.InitialState, last.UserState, last.UserInfoPresent, last.LoginFlagPresent, last.GuestFlagPresent, attempts, snapshots, navErr != nil, navTimedOut)
			if navTimedOut {
				return false, errors.New("[NAVIGATION_TIMEOUT] browser did not complete navigation or expose a usable login page")
			}
			if navErr != nil {
				return false, errors.New("[NAVIGATION_FAILED] browser navigation failed and no usable login page was available")
			}
			return false, errors.New("[LOGIN_STATUS_UNKNOWN] page did not expose a recognized login state")
		case <-ticker.C:
		}
	}
}

// CurrentUser 当前登录用户的基础信息。
type CurrentUser struct {
	Nickname string `json:"nickname"`
	UserID   string `json:"userId"`
}

// CurrentUser 从当前页面的 __INITIAL_STATE__ 读取登录用户信息。
// 需在 CheckLoginStatus 之后调用：复用已加载的 explore 页，不做额外导航。
func (a *LoginAction) CurrentUser(ctx context.Context) (*CurrentUser, error) {
	pp := a.page.Context(ctx).Timeout(2 * time.Second)

	res, err := pp.Eval(`() => {
		const u = window.__INITIAL_STATE__ && window.__INITIAL_STATE__.user;
		const info = u && u.userInfo && u.userInfo.value !== undefined ? u.userInfo.value : (u && u.userInfo);
		if (!info || info.guest) return "";
		return JSON.stringify({nickname: info.nickname, userId: info.userId || info.user_id});
	}`)
	if err != nil {
		return nil, errors.Wrap(err, "read current user state failed")
	}

	raw := res.Value.String()
	if raw == "" {
		return nil, errors.New("current user not found in page state")
	}

	var user CurrentUser
	if err := json.Unmarshal([]byte(raw), &user); err != nil {
		return nil, errors.Wrap(err, "unmarshal current user failed")
	}

	return &user, nil
}

func (a *LoginAction) Login(ctx context.Context) error {
	pp := a.page.Context(ctx)

	// 导航到小红书首页，这会触发二维码弹窗
	pp.MustNavigate("https://www.xiaohongshu.com/explore").MustWaitLoad()

	time.Sleep(2 * time.Second)

	if exists, _, _ := pp.Has(".main-container .user .link-wrapper .channel"); exists {
		return nil
	}

	pp.MustElement(".main-container .user .link-wrapper .channel")

	return nil
}

const officialQRSelector = ".login-container .qrcode-img"

func (a *LoginAction) fetchOfficialLoginQR(ctx context.Context, entryURL string) (string, bool, error) {
	navCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	_ = a.page.Context(navCtx).Navigate(entryURL)
	cancel()

	probeCtx, cancelProbe := context.WithTimeout(ctx, 25*time.Second)
	defer cancelProbe()
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	for {
		attemptCtx, cancelAttempt := context.WithTimeout(probeCtx, 2*time.Second)
		page := a.page.Context(attemptCtx)
		result, err := page.Eval(loginStatusProbe)
		if err == nil && result != nil {
			var snap loginStatusSnapshot
			if json.Unmarshal([]byte(result.Value.String()), &snap) == nil {
				switch kind := loginPageKind(snap); kind {
				case "LOGGED_IN":
					cancelAttempt()
					return "", true, nil
				case "RISK_CONTROL", "UPSTREAM_LOGIN_ERROR", "REDNOTE_REDIRECT", "UNEXPECTED_SITE":
					cancelAttempt()
					return "", false, errors.Errorf("[%s] unexpected page during QR login", kind)
				case "LOGGED_OUT":
					if snap.QR {
						loaded, _, _ := page.Has(officialQRSelector + ":is(img[src]):not([src=''])")
						if loaded {
							image, elErr := page.Element(officialQRSelector)
							if elErr == nil && image != nil {
								data, shotErr := image.Screenshot(proto.PageCaptureScreenshotFormatPng, 0)
								if shotErr == nil && len(data) > 0 {
									cancelAttempt()
									return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data), false, nil
								}
							}
						}
					}
				}
			}
		}
		cancelAttempt()
		select {
		case <-probeCtx.Done():
			return "", false, errors.New("[QR_NOT_READY] no official QR image appeared")
		case <-ticker.C:
		}
	}
}

func (a *LoginAction) FetchQrcodeImage(ctx context.Context) (string, bool, error) {
	entryURL := loginStatusEntryURL(os.Getenv("XHS_LOGIN_STATUS_ENTRY"))
	if entryURL != loginStatusURL {
		return a.fetchOfficialLoginQR(ctx, entryURL)
	}
	pp := a.page.Context(ctx)

	// 导航到小红书首页，这会触发二维码弹窗
	pp.MustNavigate("https://www.xiaohongshu.com/explore").MustWaitLoad()

	time.Sleep(2 * time.Second)

	if exists, _, _ := pp.Has(".main-container .user .link-wrapper .channel"); exists {
		return "", true, nil
	}

	src, err := pp.MustElement(".login-container .qrcode-img").Attribute("src")
	if err != nil {
		return "", false, errors.Wrap(err, "get qrcode src failed")
	}
	if src == nil || len(*src) == 0 {
		return "", false, errors.New("qrcode src is empty")
	}

	return *src, false, nil
}

func (a *LoginAction) WaitForLogin(ctx context.Context) bool {
	pp := a.page.Context(ctx)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
			if loginStatusEntryURL(os.Getenv("XHS_LOGIN_STATUS_ENTRY")) != loginStatusURL {
				probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
				result, err := a.page.Context(probeCtx).Eval(loginStatusProbe)
				cancel()
				if err == nil && result != nil {
					var snap loginStatusSnapshot
					if json.Unmarshal([]byte(result.Value.String()), &snap) == nil {
						switch loginPageKind(snap) {
						case "LOGGED_IN":
							if snap.AccountSession && !snap.QRVisible {
								return true
							}
						case "RISK_CONTROL", "UPSTREAM_LOGIN_ERROR", "REDNOTE_REDIRECT", "UNEXPECTED_SITE":
							return false
						}
					}
				}
				continue
			}
			el, err := pp.Element(".main-container .user .link-wrapper .channel")
			if err == nil && el != nil {
				return true
			}
		}
	}
}
