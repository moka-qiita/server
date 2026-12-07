package database

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gotify/server/v3/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func (s *DatabaseSuite) TestClient() {
	if client, err := s.db.GetClientByID(1); assert.NoError(s.T(), err) {
		assert.Nil(s.T(), client, "not existing client")
	}
	if client, err := s.db.GetClientByToken("asdasd"); assert.NoError(s.T(), err) {
		assert.Nil(s.T(), client, "not existing client")
	}

	user := &model.User{Name: "test", Pass: []byte{1}}
	s.db.CreateUser(user)
	assert.NotEqual(s.T(), 0, user.ID)

	if clients, err := s.db.GetClientsByUser(user.ID); assert.NoError(s.T(), err) {
		assert.Empty(s.T(), clients)
	}

	client := &model.Client{UserID: user.ID, Token: "C0000000000", Name: "android"}
	assert.NoError(s.T(), s.db.CreateClient(client))
	assert.Nil(s.T(), client.ExpiresAt, "client without inactivity seconds has no expires_at")

	if clients, err := s.db.GetClientsByUser(user.ID); assert.NoError(s.T(), err) {
		assert.Len(s.T(), clients, 1)
		assert.Contains(s.T(), clients, client)
	}

	newClient, err := s.db.GetClientByID(client.ID)
	if assert.NoError(s.T(), err) {
		assert.Equal(s.T(), client, newClient)
	}

	if newClient, err := s.db.GetClientByToken(client.Token); assert.NoError(s.T(), err) {
		assert.Equal(s.T(), client, newClient)
	}

	updateClient := &model.Client{ID: client.ID, UserID: user.ID, Token: "C0000000000", Name: "new_name"}
	s.db.UpdateClient(updateClient)
	if updatedClient, err := s.db.GetClientByID(client.ID); assert.NoError(s.T(), err) {
		assert.Equal(s.T(), updateClient, updatedClient)
	}

	lastUsed := time.Now().Add(-time.Hour)
	s.db.UpdateClientTokensLastUsedAndExpiresAt([]string{client.Token}, &lastUsed)
	newClient, err = s.db.GetClientByID(client.ID)
	if assert.NoError(s.T(), err) {
		assert.Equal(s.T(), lastUsed.Unix(), newClient.LastUsed.Unix())
	}

	s.db.DeleteClientByID(client.ID)

	if clients, err := s.db.GetClientsByUser(user.ID); assert.NoError(s.T(), err) {
		assert.Empty(s.T(), clients)
	}

	if client, err := s.db.GetClientByID(client.ID); assert.NoError(s.T(), err) {
		assert.Nil(s.T(), client)
	}
}

func (s *DatabaseSuite) TestCleanupExpiredClients() {
	user := &model.User{Name: "expiry", Pass: []byte{1}}
	s.db.CreateUser(user)

	now := time.Date(2026, 5, 9, 12, 0, 0, 0, time.UTC)
	staleDate := now.Add(-2 * time.Hour)
	freshDate := now.Add(-5 * time.Second)

	noExpiry := &model.Client{UserID: user.ID, Token: "C0", Name: "never", ExpiresAfterInactivitySeconds: 0, LastUsed: &staleDate}
	assert.NoError(s.T(), s.db.CreateClient(noExpiry))

	lastUsedStale := &model.Client{UserID: user.ID, Token: "C1", Name: "stale", LastUsed: &staleDate, ExpiresAfterInactivitySeconds: 60}
	assert.NoError(s.T(), s.db.CreateClient(lastUsedStale))

	lastUsedFresh := &model.Client{UserID: user.ID, Token: "C2", Name: "fresh", LastUsed: &freshDate, ExpiresAfterInactivitySeconds: 60}
	assert.NoError(s.T(), s.db.CreateClient(lastUsedFresh))

	createdAtFresh := &model.Client{UserID: user.ID, Token: "C3", Name: "unused", ExpiresAfterInactivitySeconds: 60, CreatedAt: freshDate}
	assert.NoError(s.T(), s.db.CreateClient(createdAtFresh))

	createdAtStale := &model.Client{UserID: user.ID, Token: "C4", Name: "unused", ExpiresAfterInactivitySeconds: 60, CreatedAt: staleDate}
	assert.NoError(s.T(), s.db.CreateClient(createdAtStale))

	expired, err := s.db.CleanupExpiredClients(now)
	assert.NoError(s.T(), err)
	assert.Len(s.T(), expired, 2)

	expiredTokens := []string{}
	for _, c := range expired {
		expiredTokens = append(expiredTokens, c.Token)
	}
	assert.Contains(s.T(), expiredTokens, lastUsedStale.Token)
	assert.Contains(s.T(), expiredTokens, createdAtStale.Token)

	for _, id := range []uint{noExpiry.ID, lastUsedFresh.ID, createdAtFresh.ID} {
		if c, err := s.db.GetClientByID(id); assert.NoError(s.T(), err) {
			assert.NotNil(s.T(), c)
		}
	}
	for _, id := range []uint{lastUsedStale.ID, createdAtStale.ID} {
		if c, err := s.db.GetClientByID(id); assert.NoError(s.T(), err) {
			assert.Nil(s.T(), c)
		}
	}
}

func (s *DatabaseSuite) TestClientExpiresAtMemoization() {
	user := &model.User{Name: "memo", Pass: []byte{1}}
	s.db.CreateUser(user)

	// CreateClient populates expires_at from CreatedAt + seconds.
	client := &model.Client{
		UserID:                        user.ID,
		Token:                         "TOKEN",
		Name:                          "client",
		CreatedAt:                     now,
		ExpiresAfterInactivitySeconds: 60,
	}
	assert.NoError(s.T(), s.db.CreateClient(client))
	if assert.NotNil(s.T(), client.ExpiresAt) {
		assert.Equal(s.T(), now.Add(60*time.Second), *client.ExpiresAt)
	}

	fetched, err := s.db.GetClientByID(client.ID)
	if assert.NoError(s.T(), err) && assert.NotNil(s.T(), fetched) {
		assert.Equal(s.T(), client.ExpiresAt.Unix(), fetched.ExpiresAt.Unix())
	}

	used := now.Add(30 * time.Second)
	assert.NoError(s.T(), s.db.UpdateClientTokensLastUsedAndExpiresAt([]string{client.Token}, &used))
	fetched, err = s.db.GetClientByID(client.ID)
	if assert.NoError(s.T(), err) && assert.NotNil(s.T(), fetched) {
		assert.Equal(s.T(), used.Unix(), fetched.LastUsed.Unix())
		assert.Equal(s.T(), used.Add(60*time.Second).Unix(), fetched.ExpiresAt.Unix())
	}

	fetched.ExpiresAfterInactivitySeconds = 120
	assert.NoError(s.T(), s.db.UpdateClient(fetched))
	if assert.NotNil(s.T(), fetched.ExpiresAt) {
		assert.Equal(s.T(), used.Add(120*time.Second).Unix(), fetched.ExpiresAt.Unix())
	}

	fetched.ExpiresAfterInactivitySeconds = 0
	assert.NoError(s.T(), s.db.UpdateClient(fetched))
	assert.Nil(s.T(), fetched.ExpiresAt)
}

func (s *DatabaseSuite) TestClientSelectHidesExpired() {
	user := &model.User{Name: "predicate", Pass: []byte{1}}
	s.db.CreateUser(user)

	pastExpiry := now.Add(-time.Second)
	futureExpiry := now.Add(time.Hour)

	expired := &model.Client{
		UserID:                        user.ID,
		Token:                         "EXPIRED",
		Name:                          "expired",
		ExpiresAfterInactivitySeconds: 60,
		ExpiresAt:                     &pastExpiry,
	}
	assert.NoError(s.T(), s.db.DB.Create(expired).Error)

	valid := &model.Client{
		UserID:                        user.ID,
		Token:                         "VALID",
		Name:                          "valid",
		ExpiresAfterInactivitySeconds: 60,
		ExpiresAt:                     &futureExpiry,
	}
	assert.NoError(s.T(), s.db.DB.Create(valid).Error)

	if c, err := s.db.GetClientByID(expired.ID); assert.NoError(s.T(), err) {
		assert.Nil(s.T(), c)
	}
	if c, err := s.db.GetClientByToken(expired.Token); assert.NoError(s.T(), err) {
		assert.Nil(s.T(), c)
	}
	if c, err := s.db.GetClientByID(valid.ID); assert.NoError(s.T(), err) {
		assert.NotNil(s.T(), c)
	}
	if c, err := s.db.GetClientByToken(valid.Token); assert.NoError(s.T(), err) {
		assert.NotNil(s.T(), c)
	}
	if cs, err := s.db.GetClientsByUser(user.ID); assert.NoError(s.T(), err) {
		assert.Len(s.T(), cs, 1)
		assert.Equal(s.T(), valid.Token, cs[0].Token)
	}
}

func (s *DatabaseSuite) TestUpdateDeletedClientDoesNotRecreateIt() {
	user := &model.User{Name: "stale", Pass: []byte{1}}
	require.NoError(s.T(), s.db.CreateUser(user))

	client := &model.Client{UserID: user.ID, Token: "CSTALE", Name: "android"}
	require.NoError(s.T(), s.db.CreateClient(client))
	require.NoError(s.T(), s.db.DeleteClientByID(client.ID))

	client.Name = "renamed"
	assert.NoError(s.T(), s.db.UpdateClient(client))

	if c, err := s.db.GetClientByID(client.ID); assert.NoError(s.T(), err) {
		assert.Nil(s.T(), c)
	}
}

type queryCounterLogger struct {
	total   int
	updates int
}

func (l *queryCounterLogger) LogMode(logger.LogLevel) logger.Interface { return l }
func (l *queryCounterLogger) Info(context.Context, string, ...any)     {}
func (l *queryCounterLogger) Warn(context.Context, string, ...any)     {}
func (l *queryCounterLogger) Error(context.Context, string, ...any)    {}
func (l *queryCounterLogger) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	sqlStr, _ := fc()
	l.total++
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(sqlStr)), "UPDATE") {
		l.updates++
	}
}

func (s *DatabaseSuite) TestUpdateClientTokensLastUsedAndExpiresAtBulkAndEmptySkip() {
	user := &model.User{Name: "bulk", Pass: []byte{1}}
	require.NoError(s.T(), s.db.CreateUser(user))

	base := time.Date(2026, 5, 9, 12, 0, 0, 0, time.UTC)
	c1 := &model.Client{UserID: user.ID, Token: "BULK1", Name: "c1", CreatedAt: base, ExpiresAfterInactivitySeconds: 0}
	c2 := &model.Client{UserID: user.ID, Token: "BULK2", Name: "c2", CreatedAt: base, ExpiresAfterInactivitySeconds: 60}
	c3 := &model.Client{UserID: user.ID, Token: "BULK3", Name: "c3", CreatedAt: base, ExpiresAfterInactivitySeconds: 120}
	c4 := &model.Client{UserID: user.ID, Token: "BULK4", Name: "c4", CreatedAt: base, ExpiresAfterInactivitySeconds: 300}
	c5 := &model.Client{UserID: user.ID, Token: "BULK5", Name: "c5", CreatedAt: base, ExpiresAfterInactivitySeconds: 0}
	untouched := &model.Client{UserID: user.ID, Token: "OTHER", Name: "other", CreatedAt: base, ExpiresAfterInactivitySeconds: 60}
	for _, c := range []*model.Client{c1, c2, c3, c4, c5, untouched} {
		require.NoError(s.T(), s.db.CreateClient(c))
	}

	counter := &queryCounterLogger{}
	countedDB := &GormDatabase{DB: s.db.DB.Session(&gorm.Session{Logger: counter})}

	used := base.Add(30 * time.Second)
	// Empty tokens must return immediately without starting a transaction or issuing queries.
	assert.NoError(s.T(), countedDB.UpdateClientTokensLastUsedAndExpiresAt(nil, &used))
	assert.NoError(s.T(), countedDB.UpdateClientTokensLastUsedAndExpiresAt([]string{}, &used))
	assert.Equal(s.T(), 0, counter.total, "empty tokens should execute 0 queries")

	// Non-empty tokens must issue a single bulk UPDATE instead of per-client UPDATEs.
	tokens := []string{c1.Token, c2.Token, c3.Token, c4.Token, c5.Token}
	require.NoError(s.T(), countedDB.UpdateClientTokensLastUsedAndExpiresAt(tokens, &used))
	assert.Equal(s.T(), 1, counter.updates, "5 clients should be updated in 1 bulk UPDATE query")

	for _, tc := range []struct {
		id         uint
		wantExpiry *time.Time
	}{
		{c1.ID, nil},
		{c2.ID, ptrTime(used.Add(60 * time.Second))},
		{c3.ID, ptrTime(used.Add(120 * time.Second))},
		{c4.ID, ptrTime(used.Add(300 * time.Second))},
		{c5.ID, nil},
	} {
		got, err := s.db.GetClientByID(tc.id)
		require.NoError(s.T(), err)
		require.NotNil(s.T(), got)
		require.NotNil(s.T(), got.LastUsed)
		assert.Equal(s.T(), used.Unix(), got.LastUsed.Unix())
		if tc.wantExpiry == nil {
			assert.Nil(s.T(), got.ExpiresAt)
		} else {
			require.NotNil(s.T(), got.ExpiresAt)
			assert.Equal(s.T(), tc.wantExpiry.Unix(), got.ExpiresAt.Unix())
		}
	}

	gotUntouched, err := s.db.GetClientByID(untouched.ID)
	require.NoError(s.T(), err)
	require.NotNil(s.T(), gotUntouched)
	assert.Nil(s.T(), gotUntouched.LastUsed)
	require.NotNil(s.T(), gotUntouched.ExpiresAt)
	assert.Equal(s.T(), base.Add(60*time.Second).Unix(), gotUntouched.ExpiresAt.Unix())

	// Also verify nil timestamp falls back to CreatedAt for expires_at.
	counter.updates = 0
	require.NoError(s.T(), countedDB.UpdateClientTokensLastUsedAndExpiresAt([]string{c2.Token, c3.Token}, nil))
	assert.Equal(s.T(), 1, counter.updates)
	gotC2, err := s.db.GetClientByID(c2.ID)
	require.NoError(s.T(), err)
	assert.Nil(s.T(), gotC2.LastUsed)
	require.NotNil(s.T(), gotC2.ExpiresAt)
	assert.Equal(s.T(), base.Add(60*time.Second).Unix(), gotC2.ExpiresAt.Unix())

	// Empty tokens must not touch d.DB / start a transaction at all.
	assert.NoError(s.T(), (&GormDatabase{}).UpdateClientTokensLastUsedAndExpiresAt(nil, &used))
}

func ptrTime(t time.Time) *time.Time {
	return &t
}

func (s *DatabaseSuite) TestUpdateClientTokensLastUsedAndExpiresAtChunksAndClears() {
	user := &model.User{Name: "chunks", Pass: []byte{1}}
	require.NoError(s.T(), s.db.CreateUser(user))

	base := time.Date(2026, 5, 9, 12, 0, 0, 0, time.UTC)
	counter := &queryCounterLogger{}
	countedDB := &GormDatabase{DB: s.db.DB.Session(&gorm.Session{Logger: counter})}

	// Non-empty tokens matching no rows must not issue any UPDATE.
	used := base.Add(30 * time.Second)
	require.NoError(s.T(), countedDB.UpdateClientTokensLastUsedAndExpiresAt([]string{"NOPE1", "NOPE2"}, &used))
	assert.Equal(s.T(), 0, counter.updates, "0-match tokens should execute 0 UPDATEs")

	// A chunk where every client has ExpiresAfterInactivitySeconds == 0
	// takes the all-nil branch and must clear stale expires_at values.
	stale := base.Add(time.Hour)
	var nilTokens []string
	var nilIDs []uint
	for i := range 3 {
		c := &model.Client{UserID: user.ID, Token: fmt.Sprintf("NIL%d", i), Name: "nil", CreatedAt: base, ExpiresAfterInactivitySeconds: 0, ExpiresAt: &stale}
		require.NoError(s.T(), s.db.DB.Create(c).Error)
		nilTokens = append(nilTokens, c.Token)
		nilIDs = append(nilIDs, c.ID)
	}
	counter.updates = 0
	require.NoError(s.T(), countedDB.UpdateClientTokensLastUsedAndExpiresAt(nilTokens, &used))
	assert.Equal(s.T(), 1, counter.updates, "all-nil chunk should be 1 UPDATE")
	for _, id := range nilIDs {
		got, err := s.db.GetClientByID(id)
		require.NoError(s.T(), err)
		require.NotNil(s.T(), got)
		assert.Nil(s.T(), got.ExpiresAt, "stale expires_at must be cleared by the all-nil branch")
	}

	// A mixed chunk must clear a stale expires_at via the CASE ELSE
	// branch for clients that no longer expire.
	mixedStale := &model.Client{UserID: user.ID, Token: "MIXSTALE", Name: "stale", CreatedAt: base, ExpiresAfterInactivitySeconds: 0, ExpiresAt: &stale}
	mixedFresh := &model.Client{UserID: user.ID, Token: "MIXFRESH", Name: "fresh", CreatedAt: base, ExpiresAfterInactivitySeconds: 60}
	require.NoError(s.T(), s.db.DB.Create(mixedStale).Error)
	require.NoError(s.T(), s.db.CreateClient(mixedFresh))
	counter.updates = 0
	require.NoError(s.T(), countedDB.UpdateClientTokensLastUsedAndExpiresAt([]string{mixedStale.Token, mixedFresh.Token}, &used))
	assert.Equal(s.T(), 1, counter.updates, "mixed chunk should be 1 UPDATE")
	gotStale, err := s.db.GetClientByID(mixedStale.ID)
	require.NoError(s.T(), err)
	require.NotNil(s.T(), gotStale)
	assert.Nil(s.T(), gotStale.ExpiresAt, "stale expires_at must be cleared by the CASE ELSE branch")

	// More than one chunk: 205 clients must take exactly 2 UPDATEs and
	// update rows in both chunks.
	var tokens []string
	var firstID, lastID uint
	for i := range 205 {
		c := &model.Client{UserID: user.ID, Token: fmt.Sprintf("CHUNK%03d", i), Name: "chunk", CreatedAt: base, ExpiresAfterInactivitySeconds: 60}
		require.NoError(s.T(), s.db.CreateClient(c))
		tokens = append(tokens, c.Token)
		if i == 0 {
			firstID = c.ID
		}
		lastID = c.ID
	}
	counter.updates = 0
	usedLater := base.Add(time.Minute)
	require.NoError(s.T(), countedDB.UpdateClientTokensLastUsedAndExpiresAt(tokens, &usedLater))
	assert.Equal(s.T(), 2, counter.updates, "205 clients should be updated in 2 chunked UPDATEs")
	for _, id := range []uint{firstID, lastID} {
		got, err := s.db.GetClientByID(id)
		require.NoError(s.T(), err)
		require.NotNil(s.T(), got)
		require.NotNil(s.T(), got.LastUsed)
		assert.Equal(s.T(), usedLater.Unix(), got.LastUsed.Unix())
		require.NotNil(s.T(), got.ExpiresAt)
		assert.Equal(s.T(), usedLater.Add(60*time.Second).Unix(), got.ExpiresAt.Unix())
	}
}
