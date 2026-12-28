package main

// Aqara cloud: login, device list, P2P bootstrap and event polling.
// The bridge only reads; it never changes a device setting.

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/salsa20/salsa"
)

type area struct{ server, appID, appKey string }

const (
	appIDIntl = "7be1984f0556276133336839"
	appIDAsia = "94549908487478b220992a70"
	keyIntl   = "Jddz01kIORDYrBzqGYgpUXKBnIHfW8E3"
	keyAsia   = "euGhPe2rcmxwculATNj45eEtnd50zp0I"
)

// App credentials of the Aqara apps, public in several open source projects.
var areas = map[string]area{
	"EU": {"https://rpc-ger.aqara.com", appIDIntl, keyIntl},
	"US": {"https://aiot-rpc-usa.aqara.com", appIDIntl, keyIntl},
	"AU": {"https://rpc-au.aqara.com", appIDIntl, keyIntl},
	"CN": {"https://aiot-rpc.aqara.cn", appIDAsia, keyIntl},
	"RU": {"https://rpc-ru.aqara.com", appIDAsia, keyAsia},
	"KR": {"https://rpc-kr.aqara.com", appIDAsia, keyAsia},
}

const loginKey = `-----BEGIN PUBLIC KEY-----
MIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQCG46slB57013JJs4Vvj5cVyMpR
9b+B2F+YJU6qhBEYbiEmIdWpFPpOuBikDs2FcPS19MiWq1IrmxJtkICGurqImRUt
4lP688IWlEmqHfSxSRf2+aH0cH8VWZ2OaZn5DWSIHIPBF2kxM71q8stmoYiV0oZs
rZzBHsMuBwA4LQdxBwIDAQAB
-----END PUBLIC KEY-----`

type cloudError struct {
	Code int
	Msg  string
}

func (e *cloudError) Error() string { return fmt.Sprintf("Aqara cloud: code %d %s", e.Code, e.Msg) }

type cloud struct {
	region          string
	area            area
	email, password string
	statePath       string

	mu        sync.Mutex
	state     struct{ PhoneID, Token, Account string }
	nextLogin time.Time // login back-off, protects the account from lock-out
	loginErr  error
	lastLogin time.Time
}

func newCloud(region, email, password, statePath string) (*cloud, error) {
	a, ok := areas[region]
	if !ok {
		return nil, fmt.Errorf("unknown region %q", region)
	}
	if s := os.Getenv("G4_CLOUD_URL"); s != "" { // tests
		a.server = s
	}
	c := &cloud{region: region, area: a, email: email, password: password, statePath: statePath}
	if b, err := os.ReadFile(statePath); err == nil {
		_ = json.Unmarshal(b, &c.state)
	}
	if acc := md5hex(region + email); c.state.Account != acc || c.state.PhoneID == "" {
		c.state.Account, c.state.PhoneID, c.state.Token = acc, strings.ToUpper(randomHex(16)), ""
	}
	return c, nil
}

func md5hex(s string) string {
	h := md5.Sum([]byte(s))
	return hex.EncodeToString(h[:])
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var httpClient = &http.Client{Timeout: 12 * time.Second}

func (c *cloud) request(ctx context.Context, method, path, payload, token string, out any) error {
	nonce, ts := randomHex(16), strconv.FormatInt(time.Now().UnixMilli(), 10)
	src := "Appid=" + c.area.appID + "&Nonce=" + nonce + "&Time=" + ts
	if token != "" {
		src += "&Token=" + token
	}
	src += "&" + payload + "&" + c.area.appKey

	target, body := c.area.server+path, io.Reader(nil)
	if method == "GET" {
		target += "?" + payload
	} else {
		body = strings.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return err
	}
	for k, v := range map[string]string{
		"Area": c.region, "Appid": c.area.appID, "Nonce": nonce, "Time": ts, "Sign": md5hex(src),
		"PhoneId": c.state.PhoneID, "Content-Type": "application/json",
	} {
		req.Header.Set(k, v)
	}
	if token != "" {
		req.Header.Set("Token", token)
	}
	res, err := httpClient.Do(req)
	if err != nil {
		var ue *url.Error // do not log the URL, it contains the device id
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("Aqara cloud unreachable: %w", err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	var env struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Result  json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(b, &env); err != nil {
		return fmt.Errorf("Aqara cloud: HTTP %d, unexpected answer", res.StatusCode)
	}
	if env.Code != 0 {
		return &cloudError{env.Code, env.Message}
	}
	if out == nil || len(env.Result) == 0 {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(env.Result))
	d.UseNumber()
	return d.Decode(out)
}

func (c *cloud) token(ctx context.Context, stale string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state.Token != "" && c.state.Token != stale {
		return c.state.Token, nil
	}
	if time.Now().Before(c.nextLogin) {
		return "", fmt.Errorf("login paused: %w", c.loginErr)
	}
	block, _ := pem.Decode([]byte(loginKey))
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return "", err
	}
	ct, err := rsa.EncryptPKCS1v15(rand.Reader, pub.(*rsa.PublicKey), []byte(md5hex(c.password)))
	if err != nil {
		return "", err
	}
	body, _ := json.Marshal(map[string]any{
		"account": c.email, "encryptType": 2, "password": base64.StdEncoding.EncodeToString(ct),
	})
	var res struct{ Token string }
	if err = c.request(ctx, "POST", "/app/v1.0/lumi/user/login", string(body), "", &res); err == nil && res.Token == "" {
		err = errors.New("Aqara cloud: login without token")
	}
	if err != nil {
		wait := 30 * time.Second
		var ce *cloudError
		if errors.As(err, &ce) {
			wait = 15 * time.Minute // e.g. 810 wrong password
		}
		c.nextLogin, c.loginErr = time.Now().Add(wait), err
		return "", err
	}
	c.state.Token, c.lastLogin = res.Token, time.Now()
	c.nextLogin = time.Now().Add(time.Minute)
	c.loginErr = errors.New("session was rejected right after login")
	if c.statePath != "" {
		b, _ := json.Marshal(c.state)
		if err := os.WriteFile(c.statePath, b, 0o600); err != nil {
			logf("could not store the session: %v", err)
		}
	}
	return c.state.Token, nil
}

// call runs an authenticated request and logs in again once if needed.
func (c *cloud) call(ctx context.Context, method, path, payload string, out any) error {
	tok, err := c.token(ctx, "")
	if err != nil {
		return err
	}
	err = c.request(ctx, method, path, payload, tok, out)
	var ce *cloudError
	if errors.As(err, &ce) && c.shouldRelogin(ce.Code) {
		if tok, err = c.token(ctx, tok); err != nil {
			return err
		}
		err = c.request(ctx, method, path, payload, tok, out)
	}
	return err
}

// shouldRelogin: 106 and 108 mean that the token is no longer valid. Other
// codes are not documented, so they justify a new login once per hour.
func (c *cloud) shouldRelogin(code int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return code == 106 || code == 108 || time.Since(c.lastLogin) > time.Hour
}

type device struct {
	DID   string `json:"did"`
	Name  string `json:"deviceName"`
	Model string `json:"model"`
}

// listDevices covers all homes of the account. The plain query only knows the
// default home, so homes shared by another account are asked one by one.
func (c *cloud) listDevices(ctx context.Context) (devices []device, homes []string, err error) {
	seen := map[string]bool{}
	query := func(prefix string) error {
		for start := 0; ; {
			var res struct {
				Devices    []device
				TotalCount int
			}
			payload := fmt.Sprintf("%ssize=300&startIndex=%d", prefix, start)
			if err := c.call(ctx, "GET", "/app/v1.0/lumi/app/position/device/query", payload, &res); err != nil {
				return err
			}
			fresh := 0
			for _, d := range res.Devices {
				if !seen[d.DID] {
					seen[d.DID] = true
					devices = append(devices, d)
					fresh++
				}
			}
			// The cloud may return less than asked for.
			if start += len(res.Devices); fresh == 0 || start >= res.TotalCount {
				return nil
			}
		}
	}
	first := query("")
	var res struct {
		Homes []struct{ HomeID, HomeName string }
	}
	if err := c.call(ctx, "GET", "/app/v1.0/lumi/app/position/query/home/list",
		"needDefaultRoom=false&size=300&startIndex=0", &res); err != nil {
		if first != nil {
			err = first
		}
		return devices, nil, err
	}
	for _, h := range res.Homes {
		homes = append(homes, h.HomeName)
		if err := query("positionId=" + h.HomeID + "&"); err != nil {
			first = fmt.Errorf("home %q: %w", h.HomeName, err)
		}
	}
	return devices, homes, first
}

// findCameras returns the cameras it found together with an error if a part of
// the account could not be read.
func (c *cloud) findCameras(ctx context.Context, g4ID string, names map[string]string) ([]camera, error) {
	devices, homes, err := c.listDevices(ctx)
	found := pickCameras(devices, g4ID, names)
	var other []string
	for _, d := range devices {
		if strings.HasPrefix(d.Model, "lumi.camera.") && kindOf(d.Model) == nil {
			other = append(other, d.Name+" = "+d.Model)
		}
	}
	if len(found) > 0 && len(other) > 0 {
		logf("cameras this app does not support: %s", strings.Join(other, ", "))
	}
	if len(found) == 0 && err == nil {
		err = fmt.Errorf("no supported camera in this Aqara account (region %s, %d homes: %s; %d devices; other cameras: %s)",
			c.region, len(homes), strings.Join(homes, ", "), len(devices), strings.Join(other, ", "))
	}
	return found, err
}

type p2pCreds struct {
	key         cs2Key
	did         []byte
	priv        *ecdh.PrivateKey
	devKey      string
	sign, stamp string
	mediaKey    []byte
}

// p2pInfo fetches the part that never changes for a device.
func (c *cloud) p2pInfo(ctx context.Context, did string) (*p2pCreds, error) {
	var info struct{ InitStringApp, P2pID, DevP2pPublicKey string }
	if err := c.call(ctx, "GET", "/app/v1.0/lumi/devex/camera/p2p/info", "did="+did, &info); err != nil {
		return nil, err
	}
	blob, err := encodeDID(info.P2pID)
	if err != nil {
		return nil, err
	}
	i := strings.LastIndexByte(info.InitStringApp, ':')
	return &p2pCreds{key: newCS2Key(info.InitStringApp[i+1:]), did: blob, devKey: info.DevP2pPublicKey}, nil
}

// p2pSign creates a fresh key pair and lets the cloud sign it.
func (c *cloud) p2pSign(ctx context.Context, did string, base *p2pCreds) (*p2pCreds, error) {
	cr := *base
	var err error
	if cr.priv, err = ecdh.X25519().GenerateKey(rand.Reader); err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]string{"devPwd": "", "did": did, "p2pAppPublicKey": cr.publicHex()})
	var res struct {
		Sign, P2pDevPublicKey string
		Time                  any
	}
	if err := c.call(ctx, "POST", "/app/v1.0/lumi/devex/camera/p2p/sign", string(body), &res); err != nil {
		return nil, err
	}
	cr.sign, cr.stamp = res.Sign, fmt.Sprint(res.Time)
	if res.P2pDevPublicKey != "" {
		cr.devKey = res.P2pDevPublicKey
	}
	raw, err := hex.DecodeString(cr.devKey)
	if err != nil {
		return nil, errors.New("Aqara cloud: bad device key")
	}
	pub, err := ecdh.X25519().NewPublicKey(raw)
	if err != nil {
		return nil, errors.New("Aqara cloud: bad device key")
	}
	cr.mediaKey, err = deriveMediaKey(cr.priv, pub)
	return &cr, err
}

func (p *p2pCreds) publicHex() string { return hex.EncodeToString(p.priv.PublicKey().Bytes()) }

func deriveMediaKey(priv *ecdh.PrivateKey, pub *ecdh.PublicKey) ([]byte, error) {
	shared, err := priv.ECDH(pub)
	if err != nil {
		return nil, err
	}
	var out, k [32]byte
	copy(k[:], shared)
	salsa.HSalsa20(&out, &[16]byte{}, &k, &salsa.Sigma)
	return out[:], nil
}

type trait struct {
	Path  string `json:"path"`
	Value any    `json:"value"`
	Time  any    `json:"traitTime"`
}

func (c *cloud) traits(ctx context.Context, did string, paths ...string) ([]trait, error) {
	var ts []map[string]any
	for _, p := range paths {
		ts = append(ts, map[string]any{"path": p, "needSubscribe": true})
	}
	body, _ := json.Marshal(map[string]any{
		"devices": []any{map[string]any{"deviceId": did, "traits": ts}}, "needParam": true,
	})
	var res []struct{ Traits []trait }
	if err := c.call(ctx, "POST", "/app/v1.0/lumi/app/qlink/trait/read", string(body), &res); err != nil || len(res) == 0 {
		return nil, err
	}
	return res[0].Traits, nil
}

type resource struct {
	ID    string `json:"resourceId"`
	Value any    `json:"value"`
	Time  any    `json:"timeStamp"`
	Old   any    `json:"oldValue"`
}

// attributes reads values by name. Only the self-test uses it.
func (c *cloud) attributes(ctx context.Context, did string, names ...string) (res []struct {
	Attr  string
	Value any
	Time  any `json:"timeStamp"`
}, err error) {
	body, _ := json.Marshal(map[string]any{"data": []any{map[string]any{"options": names, "subjectId": did}}})
	err = c.call(ctx, "POST", "/app/v1.0/lumi/res/query", string(body), &res)
	return res, err
}

func (c *cloud) resources(ctx context.Context, did string, ids ...string) (res []resource, err error) {
	body, _ := json.Marshal(map[string]any{"data": []any{map[string]any{"options": ids, "subjectId": did}}})
	err = c.call(ctx, "POST", "/app/v1.0/lumi/res/query/by/resourceId", string(body), &res)
	return res, err
}
