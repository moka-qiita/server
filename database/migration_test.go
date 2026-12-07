package database

import (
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
	// `index` tag; migration must drop it, not only omit it on fresh DBs.
	require.NoError(s.T(), rawDB.Exec(`CREATE INDEX idx_messages_id ON messages (id)`).Error)
	assert.NoError(s.T(), rawDB.Exec(`CREATE TABLE plugin_confs (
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
	assert.NoError(s.T(), rawDB.Exec(`INSERT INTO messages (application_id, message, title, priority) VALUES (1, 'hello', 't', 1)`).Error)
	assert.NoError(s.T(), sqlDB.Close())

	db, err := New("sqlite3", legacyPath, "admin", "admin", 6, true, fixedNow)
	require.NoError(s.T(), err)
	defer db.Close()

	assert.False(s.T(), db.DB.Migrator().HasIndex(new(model.Message), "idx_messages_id"), "redundant messages.id index should be dropped on upgraded db")
	assert.True(s.T(), db.DB.Migrator().HasIndex(new(model.Message), "ApplicationID"), "messages.application_id index should exist after migration")
	assert.True(s.T(), db.DB.Migrator().HasIndex(new(model.PluginConf), "UserID"), "plugin_confs.user_id index should exist after migration")
	assert.True(s.T(), db.DB.Migrator().HasIndex(new(model.PluginConf), "ApplicationID"), "plugin_confs.application_id index should exist after migration")

	freshDB, err := New("sqlite3", s.tmpDir.Path("fresh_indexes.db"), "admin", "admin", 6, true, fixedNow)
	require.NoError(s.T(), err)
	defer freshDB.Close()

	assert.False(s.T(), freshDB.DB.Migrator().HasIndex(new(model.Message), "idx_messages_id"), "messages.id should not have redundant index")
	assert.True(s.T(), freshDB.DB.Migrator().HasIndex(new(model.Message), "ApplicationID"), "messages.application_id index should exist on fresh db")
	assert.True(s.T(), freshDB.DB.Migrator().HasIndex(new(model.PluginConf), "UserID"), "plugin_confs.user_id index should exist on fresh db")
	assert.True(s.T(), freshDB.DB.Migrator().HasIndex(new(model.PluginConf), "ApplicationID"), "plugin_confs.application_id index should exist on fresh db")
}
