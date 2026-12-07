package router

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gotify/server/v3/config"
	"github.com/gotify/server/v3/mode"
	"github.com/gotify/server/v3/model"
	"github.com/gotify/server/v3/test/testdb"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/suite"
)

var (
	client        = &http.Client{}
	forbiddenJSON = `{"error":"Forbidden", "errorCode":403, "errorDescription":"you are not allowed to access this api"}`
)

func TestIntegrationSuite(t *testing.T) {
	suite.Run(t, new(IntegrationSuite))
}

type IntegrationSuite struct {
	suite.Suite
	db       *testdb.Database
	server   *httptest.Server
	closable func()
}

func (s *IntegrationSuite) BeforeTest(string, string) {
	mode.Set(mode.TestDev)
	var err error
	s.db = testdb.NewDBWithDefaultUser(s.T())
	assert.Nil(s.T(), err)

	g, closable := Create(
		s.db.GormDatabase,
		&model.VersionInfo{Version: "1.0.0", BuildDate: "2018-02-20-17:30:47", Commit: "asdasds"},
		&config.Configuration{
			Server:           config.Server{MaxBodyBytes: 1024},
			PassStrength:     5,
			LocalAuthEnabled: true,
			OIDC:             config.OIDC{IDPName: "Company XYZ SSO"},
		},
	)
	s.closable = closable
	s.server = httptest.NewServer(g)
}

func (s *IntegrationSuite) AfterTest(string, string) {
	s.closable()
	s.db.Close()
	s.server.Close()
}

func (s *IntegrationSuite) TestVersionInfo() {
	req := s.newRequest("GET", "version", "")

	doRequestAndExpect(s.T(), req, 200, `{"version":"1.0.0", "commit":"asdasds", "buildDate":"2018-02-20-17:30:47"}`)
}

func (s *IntegrationSuite) TestGotifyInfo() {
	req := s.newRequest("GET", "gotifyinfo", "")
	doRequestAndExpect(s.T(), req, 200, `{"version":"1.0.0", "oidc":false, "register":false, "localAuth":true, "oidcIdpName":"Company XYZ SSO", "oidcAutoRedirect":false}`)
}

func (s *IntegrationSuite) TestHeaderInProd() {
	mode.Set(mode.Prod)
	req := s.newRequest("GET", "version", "")

	res, err := client.Do(req)
	assert.Nil(s.T(), err)
	assert.Empty(s.T(), res.Header.Get("Access-Control-Allow-Origin"))
}

func TestHeadersFromConfiguration(t *testing.T) {
	mode.Set(mode.Prod)
	db := testdb.NewDBWithDefaultUser(t)
	defer db.Close()

	config := config.Configuration{PassStrength: 5}
	config.Server.ResponseHeaders = map[string]string{
		"New-Cool-Header":             "Nice",
		"Access-Control-Allow-Origin": "http://test1.com",
	}

	g, closable := Create(
		db.GormDatabase,
		&model.VersionInfo{Version: "1.0.0", BuildDate: "2018-02-20-17:30:47", Commit: "asdasds"},
		&config,
	)
	server := httptest.NewServer(g)

	defer func() {
		closable()
		server.Close()
	}()

	req, err := http.NewRequest("GET", fmt.Sprintf("%s/%s", server.URL, "version"), nil)
	req.Header.Add("Content-Type", "application/json")
	assert.Nil(t, err)

	res, err := client.Do(req)
	assert.Nil(t, err)
	assert.Equal(t, "http://test1.com", res.Header.Get("Access-Control-Allow-Origin"))
	assert.Equal(t, "Nice", res.Header.Get("New-Cool-Header"))
}

func TestHeadersFromCORSConfig(t *testing.T) {
	mode.Set(mode.Prod)
	db := testdb.NewDBWithDefaultUser(t)
	defer db.Close()

	config := config.Configuration{PassStrength: 5}
	config.Server.Cors.AllowOrigins = []string{"---", "http://test.com"}

	g, closable := Create(
		db.GormDatabase,
		&model.VersionInfo{Version: "1.0.0", BuildDate: "2018-02-20-17:30:47", Commit: "asdasds"},
		&config,
	)
	server := httptest.NewServer(g)

	defer func() {
		closable()
		server.Close()
	}()

	req, err := http.NewRequest("GET", fmt.Sprintf("%s/%s", server.URL, "version"), nil)
	req.Header.Add("Content-Type", "application/json")
	req.Header.Add("Origin", "http://test.com")
	assert.Nil(t, err)

	res, err := client.Do(req)
	assert.Nil(t, err)
	assert.Equal(t, "http://test.com", res.Header.Get("Access-Control-Allow-Origin"))
}

func TestInvalidOrigin(t *testing.T) {
	mode.Set(mode.Prod)
	db := testdb.NewDBWithDefaultUser(t)
	defer db.Close()

	config := config.Configuration{PassStrength: 5}
	config.Server.Cors.AllowOrigins = []string{"---", "http://test.com"}

	g, closable := Create(
		db.GormDatabase,
		&model.VersionInfo{Version: "1.0.0", BuildDate: "2018-02-20-17:30:47", Commit: "asdasds"},
		&config,
	)
	server := httptest.NewServer(g)

	defer func() {
		closable()
		server.Close()
	}()

	req, err := http.NewRequest("GET", fmt.Sprintf("%s/%s", server.URL, "version"), nil)
	req.Header.Add("Origin", "http://test1.com")
	assert.Nil(t, err)

	res, err := client.Do(req)
	assert.Nil(t, err)
	assert.Equal(t, "", res.Header.Get("Access-Control-Allow-Origin"))
	assert.Equal(t, http.StatusForbidden, res.StatusCode)
}

func TestAllowedOriginFromResponseHeaders(t *testing.T) {
	mode.Set(mode.Prod)
	db := testdb.NewDBWithDefaultUser(t)
	defer db.Close()

	config := config.Configuration{PassStrength: 5}
	config.Server.ResponseHeaders = map[string]string{
		"Access-Control-Allow-Origin":  "http://test1.com",
		"Access-Control-Allow-Methods": "GET,POST",
	}

	g, closable := Create(
		db.GormDatabase,
		&model.VersionInfo{Version: "1.0.0", BuildDate: "2018-02-20-17:30:47", Commit: "asdasds"},
		&config,
	)
	server := httptest.NewServer(g)

	defer func() {
		closable()
		server.Close()
	}()

	req, err := http.NewRequest("GET", fmt.Sprintf("%s/%s", server.URL, "version"), nil)
	req.Header.Add("Origin", "http://test1.com")
	assert.Nil(t, err)

	res, err := client.Do(req)
	assert.Nil(t, err)
	assert.Equal(t, "http://test1.com", res.Header.Get("Access-Control-Allow-Origin"))
	assert.Equal(t, http.StatusOK, res.StatusCode)

	req.Header.Set("Origin", "http://example.com")
	res, err = client.Do(req)
	assert.Nil(t, err)
	assert.Equal(t, "http://test1.com", res.Header.Get("Access-Control-Allow-Origin"))
	assert.Equal(t, http.StatusForbidden, res.StatusCode)
}

func TestAllowedWildcardOriginInHeader(t *testing.T) {
	mode.Set(mode.Prod)
	db := testdb.NewDBWithDefaultUser(t)
	defer db.Close()

	config := config.Configuration{PassStrength: 5}
	config.Server.ResponseHeaders = map[string]string{
		"Access-Control-Allow-Origin":  "*",
		"Access-Control-Allow-Methods": "GET,POST",
	}

	g, closable := Create(
		db.GormDatabase,
		&model.VersionInfo{Version: "1.0.0", BuildDate: "2018-02-20-17:30:47", Commit: "asdasds"},
		&config,
	)
	server := httptest.NewServer(g)

	defer func() {
		closable()
		server.Close()
	}()

	req, err := http.NewRequest("GET", fmt.Sprintf("%s/%s", server.URL, "version"), nil)
	req.Header.Add("Origin", "http://test1.com")
	assert.Nil(t, err)

	res, err := client.Do(req)
	assert.Nil(t, err)
	assert.Equal(t, "*", res.Header.Get("Access-Control-Allow-Origin"))
	assert.Equal(t, http.StatusOK, res.StatusCode)
}

func TestCORSHeaderRegex(t *testing.T) {
	mode.Set(mode.Prod)
	db := testdb.NewDBWithDefaultUser(t)
	defer db.Close()

	config := config.Configuration{PassStrength: 5}
	config.Server.Cors.AllowOrigins = []string{"---", "^http://test\\d{3}.com$"}

	g, closable := Create(
		db.GormDatabase,
		&model.VersionInfo{Version: "1.0.0", BuildDate: "2018-02-20-17:30:47", Commit: "asdasds"},
		&config,
	)
	server := httptest.NewServer(g)

	defer func() {
		closable()
		server.Close()
	}()

	req, err := http.NewRequest("GET", fmt.Sprintf("%s/%s", server.URL, "version"), nil)
	req.Header.Add("Content-Type", "application/json")
	req.Header.Add("Origin", "http://test123.com")
	assert.Nil(t, err)

	res, err := client.Do(req)
	assert.Nil(t, err)
	assert.Equal(t, "http://test123.com", res.Header.Get("Access-Control-Allow-Origin"))
}

// We want headers in cors config to override the responseheaders config.
func TestCORSConfigOverride(t *testing.T) {
	mode.Set(mode.Prod)
	db := testdb.NewDBWithDefaultUser(t)
	defer db.Close()

	config := config.Configuration{PassStrength: 5}
	config.Server.ResponseHeaders = map[string]string{
		"New-Cool-Header":              "Nice",
		"Access-Control-Allow-Origin":  "http://example.com/",
		"Access-Control-Allow-Methods": "321test",
		"Access-Control-Allow-Headers": "some-headers",
	}
	config.Server.Cors.AllowOrigins = []string{"http://test123.com", "aaa"}
	config.Server.Cors.AllowMethods = []string{"GET", "OPTIONS"}
	config.Server.Cors.AllowHeaders = []string{"Content-Type"}

	g, closable := Create(
		db.GormDatabase,
		&model.VersionInfo{Version: "1.0.0", BuildDate: "2018-02-20-17:30:47", Commit: "asdasds"},
		&config,
	)
	server := httptest.NewServer(g)

	defer func() {
		closable()
		server.Close()
	}()

	req, err := http.NewRequest("OPTIONS", fmt.Sprintf("%s/%s", server.URL, "version"), nil)
	req.Header.Add("Content-Type", "application/json")
	req.Header.Add("Origin", "http://test123.com")
	assert.Nil(t, err)

	res, err := client.Do(req)
	assert.Nil(t, err)
	assert.Equal(t, http.StatusNoContent, res.StatusCode)
	assert.Equal(t, "Nice", res.Header.Get("New-Cool-Header"))
	assert.Equal(t, "http://test123.com", res.Header.Get("Access-Control-Allow-Origin"))
	assert.Equal(t, "GET,OPTIONS", res.Header.Get("Access-Control-Allow-Methods"))
	assert.Equal(t, "Content-Type", res.Header.Get("Access-Control-Allow-Headers"))

	req.Header.Set("Origin", "http://example.com")
	res, err = client.Do(req)
	assert.Nil(t, err)
	assert.Equal(t, http.StatusForbidden, res.StatusCode)
}

func (s *IntegrationSuite) TestOptionsRequest() {
	req := s.newRequest("OPTIONS", "version", "")

	res, err := client.Do(req)
	assert.Nil(s.T(), err)
	assert.Equal(s.T(), res.StatusCode, 200)
}

func (s *IntegrationSuite) TestSendMessage() {
	req := s.newRequest("POST", "application", `{"name": "backup-server"}`)
	req.SetBasicAuth("admin", "pw")
	res, err := client.Do(req)
	assert.Nil(s.T(), err)
	assert.Equal(s.T(), 200, res.StatusCode)
	token := &model.Application{}
	json.NewDecoder(res.Body).Decode(token)
	assert.Equal(s.T(), "backup-server", token.Name)

	req = s.newRequest("POST", "message", `{"message": "backup done", "title": "backup done"}`)
	req.Header.Add("X-Gotify-Key", token.Token)
	res, err = client.Do(req)
	assert.Nil(s.T(), err)
	assert.Equal(s.T(), 200, res.StatusCode)

	req = s.newRequest("GET", "message", "")
	req.SetBasicAuth("admin", "pw")
	res, err = client.Do(req)
	assert.Nil(s.T(), err)
	assert.Equal(s.T(), 200, res.StatusCode)
	msgs := &model.PagedMessages{}
	json.NewDecoder(res.Body).Decode(&msgs)
	assert.Len(s.T(), msgs.Messages, 1)

	msg := msgs.Messages[0]
	assert.Equal(s.T(), "backup done", msg.Message)
	assert.Equal(s.T(), "backup done", msg.Title)
	assert.Equal(s.T(), uint(1), msg.ID)
	assert.Equal(s.T(), token.ID, msg.ApplicationID)
}

func (s *IntegrationSuite) TestMaxBodyBytes() {
	s.db.User(2).AppWithToken(1, "Aapp")

	// 1024 bytes, exactly the configured limit.
	req := s.newRequest("POST", "message", `{"message":"`+strings.Repeat("a", 1010)+`"}`)
	req.Header.Add("X-Gotify-Key", "Aapp")
	res, err := client.Do(req)
	assert.Nil(s.T(), err)
	assert.Equal(s.T(), 200, res.StatusCode)

	// 1025 bytes, one byte over the limit.
	req = s.newRequest("POST", "message", `{"message":"`+strings.Repeat("a", 1011)+`"}`)
	req.Header.Add("X-Gotify-Key", "Aapp")
	doRequestAndExpect(s.T(), req, 413, `{"error":"Request Entity Too Large", "errorCode":413, "errorDescription":"http: request body too large"}`)
}

func (s *IntegrationSuite) TestPluginLoadFail_expectPanic() {
	db := testdb.NewDBWithDefaultUser(s.T())
	defer db.Close()

	assert.Panics(s.T(), func() {
		Create(db.GormDatabase, new(model.VersionInfo), &config.Configuration{
			PluginsDir: "<THIS_PATH_IS_MALFORMED>",
		})
	})
}

func (s *IntegrationSuite) TestAuthentication() {
	req := s.newRequest("GET", "current/user", "")
	req.SetBasicAuth("admin", "pw")
	doRequestAndExpect(s.T(), req, 200, `{"id": 1, "name": "admin", "admin": true, "createdAt":"2020-01-01T00:00:00Z"}`)

	req = s.newRequest("GET", "current/user", "")
	req.SetBasicAuth("jmattheis", "pw")
	doRequestAndExpect(s.T(), req, 401, `{"error":"Unauthorized", "errorCode":401, "errorDescription":"you need to provide a valid access token or user credentials to access this api"}`)

	req = s.newRequest("POST", "user", `{"name": "normal", "pass": "secret"}`)
	req.SetBasicAuth("admin", "pw")
	doRequestAndExpect(s.T(), req, 200, `{"id": 2, "name": "normal", "admin": false, "createdAt":"2020-01-01T00:00:00Z"}`)

	req = s.newRequest("POST", "user", `{"name": "normal2", "pass": "secret"}`)
	req.SetBasicAuth("normal", "secret")
	doRequestAndExpect(s.T(), req, 403, forbiddenJSON)

	req = s.newRequest("POST", "message", `{"message": "backup done", "title": "backup"}`)
	req.SetBasicAuth("normal", "secret")
	doRequestAndExpect(s.T(), req, 400, `{"error":"Bad Request", "errorCode":400, "errorDescription":"appid is required when not authenticating with an application token"}`)

	req = s.newRequest("GET", "current/user", "")
	req.SetBasicAuth("normal", "secret")
	doRequestAndExpect(s.T(), req, 200, `{"id": 2, "name": "normal", "admin": false, "createdAt":"2020-01-01T00:00:00Z"}`)

	req = s.newRequest("POST", "client", `{"name": "android-client"}`)
	req.SetBasicAuth("normal", "secret")
	res, err := client.Do(req)
	assert.Nil(s.T(), err)
	assert.Equal(s.T(), 200, res.StatusCode)
	token := &model.Application{}
	json.NewDecoder(res.Body).Decode(token)
	assert.Equal(s.T(), "android-client", token.Name)
}

func (s *IntegrationSuite) TestCreateUser_RequiresElevatedAdmin() {
	s.db.AdminUser(2).ClientWithToken(1, "Cadminplain").ElevatedClientWithToken(2, "Cadminelevated")
	s.db.User(3).ElevatedClientWithToken(3, "Cnormalelevated")

	body := `{"name": "newadmin", "pass": "secret", "admin": true}`

	// admin, but not elevated
	req := s.newRequest("POST", "user", body)
	req.Header.Set("X-Gotify-Key", "Cadminplain")
	doRequestAndExpect(s.T(), req, 403, `{"error":"Forbidden", "errorCode":403, "errorDescription":"session not elevated, use basic auth or call /client:elevate"}`)
	s.db.AssertUsernameNotExist("newadmin")

	// elevated, but not admin
	req = s.newRequest("POST", "user", body)
	req.Header.Set("X-Gotify-Key", "Cnormalelevated")
	doRequestAndExpect(s.T(), req, 403, forbiddenJSON)
	s.db.AssertUsernameNotExist("newadmin")

	// elevated admin
	req = s.newRequest("POST", "user", body)
	req.Header.Set("X-Gotify-Key", "Cadminelevated")
	doRequestAndExpect(s.T(), req, 200, `{"id": 4, "name": "newadmin", "admin": true, "createdAt":"2020-01-01T00:00:00Z"}`)
	created, err := s.db.GetUserByName("newadmin")
	assert.NoError(s.T(), err)
	assert.NotNil(s.T(), created)
}

func (s *IntegrationSuite) newRequest(method, url, body string) *http.Request {
	req, err := http.NewRequest(method, fmt.Sprintf("%s/%s", s.server.URL, url), strings.NewReader(body))
	req.Header.Add("Content-Type", "application/json")
	assert.Nil(s.T(), err)
	return req
}

func doRequestAndExpect(t *testing.T, req *http.Request, code int, json string) {
	res, err := client.Do(req)
	assert.Nil(t, err)
	buf := new(bytes.Buffer)
	buf.ReadFrom(res.Body)

	assert.Equal(t, code, res.StatusCode)
	assert.JSONEq(t, json, buf.String())
}

func TestAccessLoggerSuppressionAndTokenMasking(t *testing.T) {
	prevMode := mode.Get()
	mode.Set(mode.TestDev)
	var buf bytes.Buffer
	origLogger := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() {
		log.Logger = origLogger
		mode.Set(prevMode)
	})

	g := gin.New()
	g.Use(accessLogger())
	g.Match([]string{http.MethodGet, http.MethodHead, http.MethodPost}, "/health", func(c *gin.Context) {
		if c.Query("fail") == "1" {
			c.Status(http.StatusInternalServerError)
			return
		}
		c.Status(http.StatusOK)
	})
	g.Match([]string{http.MethodGet, http.MethodHead, http.MethodPost}, "/static/*filepath", func(c *gin.Context) {
		switch c.Param("filepath") {
		case "/missing.js":
			c.Status(http.StatusNotFound)
		case "/cached.js":
			c.Status(http.StatusNotModified)
		default:
			c.Status(http.StatusOK)
		}
	})
	g.GET("/message", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	g.GET("/message/token=not-a-query", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	doReq := func(target, remoteAddr string) int {
		buf.Reset()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.RemoteAddr = remoteAddr
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, req)
		return rec.Code
	}

	assert.Equal(t, http.StatusOK, doReq("/health", "192.0.2.10:12345"))
	assert.Empty(t, buf.String(), "non-loopback 200 /health should not be logged")

	assert.Equal(t, http.StatusInternalServerError, doReq("/health?fail=1", "127.0.0.1:12345"))
	assert.NotEmpty(t, buf.String(), "500 /health should be logged")

	assert.Equal(t, http.StatusOK, doReq("/static/app.js", "192.0.2.10:12345"))
	assert.Empty(t, buf.String(), "200 /static/ should not be logged")

	assert.Equal(t, http.StatusNotFound, doReq("/static/missing.js", "192.0.2.10:12345"))
	assert.NotEmpty(t, buf.String(), "404 /static/ should be logged")

	assert.Equal(t, http.StatusNotModified, doReq("/static/cached.js", "192.0.2.10:12345"))
	assert.Empty(t, buf.String(), "304 /static/ should not be logged")

	assert.Equal(t, http.StatusOK, doReq("/message?token=secret123&limit=10", "192.0.2.10:12345"))
	assert.Contains(t, buf.String(), "token=[masked]&limit=10")
	assert.NotContains(t, buf.String(), "secret123")

	assert.Equal(t, http.StatusOK, doReq("/message?limit=10&token=secret456", "192.0.2.10:12345"))
	assert.Contains(t, buf.String(), "token=[masked]")
	assert.NotContains(t, buf.String(), "secret456")

	assert.Equal(t, http.StatusOK, doReq("/message?Token=secret789", "192.0.2.10:12345"))
	assert.Contains(t, buf.String(), "token=[masked]")
	assert.NotContains(t, buf.String(), "secret789")

	assert.Equal(t, http.StatusOK, doReq("/message/token=not-a-query?limit=10", "192.0.2.10:12345"))
	assert.Contains(t, buf.String(), "/message/token=not-a-query?limit=10", "token masking must not alter path when query has no token")

	doMethodReq := func(method, target string) int {
		buf.Reset()
		req := httptest.NewRequest(method, target, nil)
		req.RemoteAddr = "192.0.2.10:12345"
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, req)
		return rec.Code
	}

	assert.Equal(t, http.StatusOK, doMethodReq(http.MethodHead, "/health"))
	assert.Empty(t, buf.String(), "200 HEAD /health should not be logged")

	assert.Equal(t, http.StatusOK, doMethodReq(http.MethodPost, "/health"))
	assert.NotEmpty(t, buf.String(), "200 POST /health must be logged")

	assert.Equal(t, http.StatusOK, doMethodReq(http.MethodHead, "/static/app.js"))
	assert.Empty(t, buf.String(), "200 HEAD /static/ should not be logged")

	assert.Equal(t, http.StatusOK, doMethodReq(http.MethodPost, "/static/app.js"))
	assert.NotEmpty(t, buf.String(), "200 POST /static/ must be logged")
}

func TestAccessLoggerSuppressionWithRealRouter(t *testing.T) {
	prevMode := mode.Get()
	mode.Set(mode.TestDev)
	var buf bytes.Buffer
	origLogger := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() {
		log.Logger = origLogger
		mode.Set(prevMode)
	})

	db := testdb.NewDBWithDefaultUser(t)
	t.Cleanup(db.Close)
	db.User(2).AppWithToken(1, "Aapp")

	g, closable := Create(
		db.GormDatabase,
		&model.VersionInfo{Version: "1.0.0", BuildDate: "2018-02-20-17:30:47", Commit: "asdasds"},
		&config.Configuration{
			PassStrength:     5,
			LocalAuthEnabled: true,
		},
	)
	t.Cleanup(closable)

	buf.Reset()
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	g.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Empty(t, buf.String(), "200 GET /health should be suppressed")

	buf.Reset()
	req = httptest.NewRequest(http.MethodHead, "/health", nil)
	rec = httptest.NewRecorder()
	g.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Empty(t, buf.String(), "200 HEAD /health should be suppressed")

	buf.Reset()
	req = httptest.NewRequest(http.MethodGet, "/static/../version", nil)
	rec = httptest.NewRecorder()
	g.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.NotEmpty(t, buf.String(), "GET /static/../version must be logged")

	buf.Reset()
	req = httptest.NewRequest(http.MethodPost, "/static/../message", strings.NewReader(`{"message":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Gotify-Key", "Aapp")
	rec = httptest.NewRecorder()
	g.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.NotEmpty(t, buf.String(), "POST /static/../message must be logged")

	buf.Reset()
	req = httptest.NewRequest(http.MethodDelete, "/static/../user/2", nil)
	req.SetBasicAuth("admin", "pw")
	rec = httptest.NewRecorder()
	g.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.NotEmpty(t, buf.String(), "DELETE /static/../user/2 must be logged")
}

func TestAccessLoggerTokenMaskingEdgeCases(t *testing.T) {
	prevMode := mode.Get()
	mode.Set(mode.TestDev)
	var buf bytes.Buffer
	origLogger := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() {
		log.Logger = origLogger
		mode.Set(prevMode)
	})

	g := gin.New()
	g.Use(accessLogger())
	g.GET("/message", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	tests := []struct {
		name      string
		target    string
		wantPath  string
		forbidSub []string
	}{
		{
			name:      "percent-encoded first char of token key",
			target:    "/message?%74oken=secret1",
			wantPath:  "/message?token=[masked]",
			forbidSub: []string{"secret1"},
		},
		{
			name:      "percent-encoded middle char of token key",
			target:    "/message?t%6fken=secret2",
			wantPath:  "/message?token=[masked]",
			forbidSub: []string{"secret2"},
		},
		{
			name:      "multiple encoded token params",
			target:    "/message?limit=10&%74oken=secret1&t%6Fken=secret2",
			wantPath:  "/message?limit=10&token=[masked]&token=[masked]",
			forbidSub: []string{"secret1", "secret2"},
		},
		{
			name:     "non-token params with token substring must remain intact",
			target:   "/message?xtoken=keep1&access_token=keep2&note=x_token=y",
			wantPath: "/message?xtoken=keep1&access_token=keep2&note=x_token=y",
		},
		{
			name:     "empty token value is consistently masked",
			target:   "/message?token=&limit=10",
			wantPath: "/message?token=[masked]&limit=10",
		},
		{
			name:      "mixed token and access_token",
			target:    "/message?token=secret3&access_token=keep3",
			wantPath:  "/message?token=[masked]&access_token=keep3",
			forbidSub: []string{"secret3"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			buf.Reset()
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			req.RemoteAddr = "192.0.2.10:12345"
			rec := httptest.NewRecorder()
			g.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusOK, rec.Code)

			var entry map[string]any
			assert.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
			assert.Equal(t, tc.wantPath, entry["path"])
			for _, forbidden := range tc.forbidSub {
				assert.NotContains(t, buf.String(), forbidden)
			}
		})
	}
}
