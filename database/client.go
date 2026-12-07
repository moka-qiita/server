package database

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/gotify/server/v3/model"
	"gorm.io/gorm"
)

// GetClientByID returns the client for the given id or nil.
func (d *GormDatabase) GetClientByID(id uint) (*model.Client, error) {
	client := new(model.Client)
	err := d.notExpired(d.DB.Where("id = ?", id)).Find(client).Error
	if err == gorm.ErrRecordNotFound {
		err = nil
	}
	if client.ID == id {
		return client, err
	}
	return nil, err
}

// GetClientByToken returns the client for the given token or nil.
func (d *GormDatabase) GetClientByToken(token string) (*model.Client, error) {
	client := new(model.Client)
	err := d.notExpired(d.DB.Where("token = ?", token)).Find(client).Error
	if err == gorm.ErrRecordNotFound {
		err = nil
	}
	if client.Token == token {
		return client, err
	}
	return nil, err
}

// CreateClient creates a client.
func (d *GormDatabase) CreateClient(client *model.Client) error {
	if client.CreatedAt.IsZero() {
		client.CreatedAt = d.DB.NowFunc()
	}
	client.PopulateExpiresAt()
	return d.DB.Create(client).Error
}

// GetClientsByUser returns all clients from a user.
func (d *GormDatabase) GetClientsByUser(userID uint) ([]*model.Client, error) {
	var clients []*model.Client
	err := d.notExpired(d.DB.Where("user_id = ?", userID)).Find(&clients).Error
	if err == gorm.ErrRecordNotFound {
		err = nil
	}
	return clients, err
}

// DeleteClientByID deletes a client by its id.
func (d *GormDatabase) DeleteClientByID(id uint) error {
	return d.DB.Where("id = ?", id).Delete(&model.Client{}).Error
}

// UpdateClient updates a client.
func (d *GormDatabase) UpdateClient(client *model.Client) error {
	client.PopulateExpiresAt()
	return d.updateExisting(client)
}

// UpdateClientTokensLastUsed updates the last used timestamp of clients and
// keeps the expires_at in sync.
func (d *GormDatabase) UpdateClientTokensLastUsedAndExpiresAt(tokens []string, t *time.Time) error {
	if len(tokens) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(tokens))
	uniqueTokens := make([]string, 0, len(tokens))
	for _, token := range tokens {
		if _, ok := seen[token]; ok {
			continue
		}
		seen[token] = struct{}{}
		uniqueTokens = append(uniqueTokens, token)
	}
	return d.DB.Transaction(func(tx *gorm.DB) error {
		const chunkSize = 200
		clients := make([]*model.Client, 0, min(len(uniqueTokens), chunkSize))
		for start := 0; start < len(uniqueTokens); start += chunkSize {
			end := min(start+chunkSize, len(uniqueTokens))
			var chunkClients []*model.Client
			if err := tx.Where("token IN (?)", uniqueTokens[start:end]).Order("id ASC").Find(&chunkClients).Error; err != nil {
				return err
			}
			clients = append(clients, chunkClients...)
		}
		if len(clients) == 0 {
			return nil
		}
		slices.SortFunc(clients, func(a, b *model.Client) int {
			return cmp.Compare(a.ID, b.ID)
		})
		for start := 0; start < len(clients); start += chunkSize {
			end := min(start+chunkSize, len(clients))
			chunk := clients[start:end]
			ids := make([]uint, len(chunk))
			var caseSQL strings.Builder
			args := make([]any, 0, len(chunk)*2)
			for i, c := range chunk {
				ids[i] = c.ID
				c.LastUsed = t
				c.PopulateExpiresAt()
				if c.ExpiresAt != nil {
					if caseSQL.Len() == 0 {
						caseSQL.WriteString("CASE id")
					}
					caseSQL.WriteString(" WHEN ? THEN ?")
					args = append(args, c.ID, *c.ExpiresAt)
				}
			}
			updates := map[string]any{
				"last_used": t,
			}
			if caseSQL.Len() == 0 {
				updates["expires_at"] = nil
			} else {
				// ELSE NULLIF(expires_at, expires_at) evaluates to NULL for
				// every row while carrying the column's type. A plain
				// ELSE NULL makes PostgreSQL resolve the CASE result type
				// to text (unknown-typed parameters + NULL) and reject the
				// UPDATE with SQLSTATE 42804.
				caseSQL.WriteString(" ELSE NULLIF(expires_at, expires_at) END")
				updates["expires_at"] = gorm.Expr(caseSQL.String(), args...)
			}
			if err := tx.Model(&model.Client{}).Where("id IN ?", ids).Updates(updates).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// UpdateClientElevatedUntil updates the elevated_until timestamp of a client by token.
func (d *GormDatabase) UpdateClientElevatedUntil(id uint, t *time.Time) error {
	return d.DB.Model(&model.Client{}).Where("id = ?", id).Update("elevated_until", t).Error
}

// CleanupExpiredClients deletes clients whose expires_at has passed.
func (d *GormDatabase) CleanupExpiredClients(now time.Time) ([]*model.Client, error) {
	var expired []*model.Client
	if err := d.DB.Where("expires_at IS NOT NULL AND expires_at <= ?", now).Find(&expired).Error; err != nil {
		return nil, err
	}
	if len(expired) == 0 {
		return nil, nil
	}
	ids := make([]uint, len(expired))
	for i, c := range expired {
		ids[i] = c.ID
	}
	if err := d.DB.Where("id IN ?", ids).Delete(&model.Client{}).Error; err != nil {
		return nil, err
	}
	return expired, nil
}

func (d *GormDatabase) notExpired(tx *gorm.DB) *gorm.DB {
	return tx.Where("expires_at IS NULL OR expires_at > ?", d.DB.NowFunc())
}
