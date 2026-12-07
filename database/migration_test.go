package database

import (
	"errors"
	"strings"
	"testing"

	"github.com/gotify/server/v3/model"
	"github.com/gotify/server/v3/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestMigration(t *testing.T) {
	suite.Run(t, &MigrationSuite{})
}

type MigrationSuite struct {
	suite.Suite
	tmpDir test.TmpDir
}

func (s *MigrationSuite) BeforeTest(suiteName, testName string) {
	s.tmpDir = test.NewTmpDir("gotify_migrationsuite")
	db, err := gorm.Open(sqlite.Open(s.tmpDir.Path("test_obsolete.db")), &gorm.Config{})
	assert.NoError(s.T(), err)
	sqlDB, err := db.DB()
	assert.NoError(s.T(), err)
	defer sqlDB.Close()

	assert.Nil(s.T(), db.Migrator().CreateTable(new(model.User)))
	assert.Nil(s.T(), db.Create(&model.User{
		Name:  "test_user",
		Admin: true,
	}).Error)

	// we should not be able to create applications by now
	assert.False(s.T(), db.Migrator().HasTable(new(model.Application)))
}

func (s *MigrationSuite) AfterTest(suiteName, testName string) {
	assert.Nil(s.T(), s.tmpDir.Clean())
}

func (s *MigrationSuite) TestMigration() {
	db, err := New("sqlite3", s.tmpDir.Path("test_obsolete.db"), "admin", "admin", 6, true, fixedNow)
	assert.Nil(s.T(), err)
	defer db.Close()

	assert.True(s.T(), db.DB.Migrator().HasTable(new(model.Application)))

	// a user already exist, not adding a new user
	if user, err := db.GetUserByName("admin"); assert.NoError(s.T(), err) {
		assert.Nil(s.T(), user)
	}

	// the old user should persist
	if user, err := db.GetUserByName("test_user"); assert.NoError(s.T(), err) {
		assert.Equal(s.T(), true, user.Admin)
	}

	// we should be able to create applications
	if user, err := db.GetUserByName("test_user"); assert.NoError(s.T(), err) {
		assert.Nil(s.T(), db.CreateApplication(&model.Application{
			Token:       "A1234",
			UserID:      user.ID,
			Description: "this is a test application",
			Name:        "test application",
		}))
	}
	if app, err := db.GetApplicationByToken("A1234"); assert.NoError(s.T(), err) {
		assert.Equal(s.T(), "test application", app.Name)
	}
}

func sqliteIndexColumns(t *testing.T, db *gorm.DB, indexName string) []string {
	t.Helper()
	type pragmaRow struct {
		Seqno int    `gorm:"column:seqno"`
		Cid   int    `gorm:"column:cid"`
		Name  string `gorm:"column:name"`
	}
	var rows []pragmaRow
	require.NoError(t, db.Raw("PRAGMA index_info('"+indexName+"')").Scan(&rows).Error)
	cols := make([]string, len(rows))
	for i, r := range rows {
		cols[i] = r.Name
	}
	return cols
}

func (s *MigrationSuite) TestMigrationAddsMissingIndexes() {
	legacyPath := s.tmpDir.Path("legacy_indexes.db")
	rawDB, err := gorm.Open(sqlite.Open(legacyPath), &gorm.Config{})
	require.NoError(s.T(), err)
	sqlDB, err := rawDB.DB()
	require.NoError(s.T(), err)

	require.NoError(s.T(), rawDB.Exec(`CREATE TABLE messages (
		id integer PRIMARY KEY AUTOINCREMENT,
		application_id integer,
		message text,
		title text,
		priority integer,
		extras blob,
		date datetime
	)`).Error)
	// Older schemas carried a redundant index on the primary key via the
	// `index` tag and a single-column index on application_id; migration
	// must drop both and create the composite (application_id, id) index.
	require.NoError(s.T(), rawDB.Exec(`CREATE INDEX idx_messages_id ON messages (id)`).Error)
	require.NoError(s.T(), rawDB.Exec(`CREATE INDEX idx_messages_application_id ON messages (application_id)`).Error)
	require.NoError(s.T(), rawDB.Exec(`CREATE TABLE plugin_confs (
		id integer PRIMARY KEY AUTOINCREMENT,
		user_id integer,
		module_path text,
		token varchar(180),
		application_id integer,
		enabled numeric,
		created_at datetime,
		config blob,
		storage blob
	)`).Error)
	require.NoError(s.T(), rawDB.Exec(`INSERT INTO messages (application_id, message, title, priority) VALUES (1, 'hello', 't', 1)`).Error)
	require.NoError(s.T(), sqlDB.Close())

	db, err := New("sqlite3", legacyPath, "admin", "admin", 6, true, fixedNow)
	require.NoError(s.T(), err)
	defer db.Close()

	assert.False(s.T(), db.DB.Migrator().HasIndex(new(model.Message), "idx_messages_id"), "redundant messages.id index should be dropped on upgraded db")
	assert.False(s.T(), db.DB.Migrator().HasIndex(new(model.Message), "idx_messages_application_id"), "legacy single-column messages.application_id index should be dropped on upgraded db")
	assert.True(s.T(), db.DB.Migrator().HasIndex(new(model.Message), "idx_messages_application_id_id"), "composite messages(application_id, id) index should exist after migration")
	assert.Equal(s.T(), []string{"application_id", "id"}, sqliteIndexColumns(s.T(), db.DB, "idx_messages_application_id_id"))
	assert.True(s.T(), db.DB.Migrator().HasIndex(new(model.PluginConf), "UserID"), "plugin_confs.user_id index should exist after migration")
	assert.True(s.T(), db.DB.Migrator().HasIndex(new(model.PluginConf), "ApplicationID"), "plugin_confs.application_id index should exist after migration")

	freshDB, err := New("sqlite3", s.tmpDir.Path("fresh_indexes.db"), "admin", "admin", 6, true, fixedNow)
	require.NoError(s.T(), err)
	defer freshDB.Close()

	assert.False(s.T(), freshDB.DB.Migrator().HasIndex(new(model.Message), "idx_messages_id"), "messages.id should not have redundant index")
	assert.False(s.T(), freshDB.DB.Migrator().HasIndex(new(model.Message), "idx_messages_application_id"), "fresh db should not have single-column messages.application_id index")
	assert.True(s.T(), freshDB.DB.Migrator().HasIndex(new(model.Message), "idx_messages_application_id_id"), "composite messages(application_id, id) index should exist on fresh db")
	assert.Equal(s.T(), []string{"application_id", "id"}, sqliteIndexColumns(s.T(), freshDB.DB, "idx_messages_application_id_id"))
	assert.True(s.T(), freshDB.DB.Migrator().HasIndex(new(model.PluginConf), "UserID"), "plugin_confs.user_id index should exist on fresh db")
	assert.True(s.T(), freshDB.DB.Migrator().HasIndex(new(model.PluginConf), "ApplicationID"), "plugin_confs.application_id index should exist on fresh db")
}

func (s *MigrationSuite) TestMigrationDropsLegacyIndexesBeforeAutoMigrate() {
	legacyPath := s.tmpDir.Path("order_legacy.db")
	rawDB, err := gorm.Open(sqlite.Open(legacyPath), &gorm.Config{})
	require.NoError(s.T(), err)
	sqlDB, err := rawDB.DB()
	require.NoError(s.T(), err)
	defer sqlDB.Close()

	require.NoError(s.T(), rawDB.Exec(`CREATE TABLE messages (
		id integer PRIMARY KEY AUTOINCREMENT,
		application_id integer,
		message text,
		title text,
		priority integer,
		extras blob,
		date datetime
	)`).Error)
	require.NoError(s.T(), rawDB.Exec(`CREATE INDEX idx_messages_id ON messages (id)`).Error)
	require.NoError(s.T(), rawDB.Exec(`CREATE INDEX idx_messages_application_id ON messages (application_id)`).Error)

	recorder := &queryCounterLogger{}
	loggedDB := rawDB.Session(&gorm.Session{Logger: recorder})
	require.NoError(s.T(), migrateSchema(loggedDB))

	dropIDIdx := -1
	dropAppIdx := -1
	createCompositeIdx := -1
	for i, q := range recorder.sqls {
		upper := strings.ToUpper(q)
		if strings.Contains(upper, "DROP INDEX") && strings.Contains(upper, "IDX_MESSAGES_ID") {
			dropIDIdx = i
		}
		if strings.Contains(upper, "DROP INDEX") && strings.Contains(upper, "IDX_MESSAGES_APPLICATION_ID") && !strings.Contains(upper, "IDX_MESSAGES_APPLICATION_ID_ID") {
			dropAppIdx = i
		}
		if strings.Contains(upper, "CREATE INDEX") && strings.Contains(upper, "IDX_MESSAGES_APPLICATION_ID_ID") {
			createCompositeIdx = i
		}
	}

	require.NotEqual(s.T(), -1, dropIDIdx, "expected DROP INDEX for idx_messages_id")
	require.NotEqual(s.T(), -1, dropAppIdx, "expected DROP INDEX for idx_messages_application_id")
	require.NotEqual(s.T(), -1, createCompositeIdx, "expected CREATE INDEX for idx_messages_application_id_id")
	assert.Less(s.T(), dropIDIdx, createCompositeIdx, "idx_messages_id must be dropped before AutoMigrate creates the composite index")
	assert.Less(s.T(), dropAppIdx, createCompositeIdx, "idx_messages_application_id must be dropped before AutoMigrate creates the composite index")
}

type stubMigrator struct {
	gorm.Migrator
	hasTable      bool
	hasIndexSteps []bool
	hasIndexCalls int
	dropErr       error
}

func (m *stubMigrator) HasTable(any) bool {
	return m.hasTable
}

func (m *stubMigrator) HasIndex(any, string) bool {
	idx := m.hasIndexCalls
	m.hasIndexCalls++
	if idx < len(m.hasIndexSteps) {
		return m.hasIndexSteps[idx]
	}
	return false
}

func (m *stubMigrator) DropIndex(any, string) error {
	return m.dropErr
}

func (s *MigrationSuite) TestDropIndexIfExistsHandlesTOCTOUAndMissingTable() {
	// Fresh empty DB where messages table does not exist yet: must not error.
	emptyDB, err := gorm.Open(sqlite.Open(s.tmpDir.Path("empty_no_table.db")), &gorm.Config{})
	require.NoError(s.T(), err)
	sqlDB, err := emptyDB.DB()
	require.NoError(s.T(), err)
	defer sqlDB.Close()

	assert.False(s.T(), emptyDB.Migrator().HasTable(new(model.Message)))
	assert.False(s.T(), emptyDB.Migrator().HasIndex(new(model.Message), "idx_messages_id"))
	assert.False(s.T(), emptyDB.Migrator().HasIndex(new(model.Message), "idx_messages_application_id"))
	require.NoError(s.T(), dropIndexIfExists(emptyDB.Migrator(), new(model.Message), "idx_messages_id"))
	require.NoError(s.T(), dropIndexIfExists(emptyDB.Migrator(), new(model.Message), "idx_messages_application_id"))

	// TOCTOU race: DropIndex fails because another process dropped it first;
	// re-check HasIndex returns false -> treated as success.
	toctouMigrator := &stubMigrator{
		hasTable:      true,
		hasIndexSteps: []bool{true, false},
		dropErr:       errors.New("Error 1091: Can't DROP 'idx_messages_id'; check that column/key exists"),
	}
	require.NoError(s.T(), dropIndexIfExists(toctouMigrator, new(model.Message), "idx_messages_id"))
	assert.Equal(s.T(), 2, toctouMigrator.hasIndexCalls)

	// Genuine failure: DropIndex fails and index still exists -> error must propagate.
	boom := errors.New("permission denied")
	errMigrator := &stubMigrator{
		hasTable:      true,
		hasIndexSteps: []bool{true, true},
		dropErr:       boom,
	}
	assert.ErrorIs(s.T(), dropIndexIfExists(errMigrator, new(model.Message), "idx_messages_id"), boom)
	assert.Equal(s.T(), 2, errMigrator.hasIndexCalls)
}
