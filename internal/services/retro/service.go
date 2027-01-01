package retro

import (
	"context"
	"errors"
	"strings"

	"github.com/drzero42/nexorious/internal/crypto"
	"github.com/drzero42/nexorious/internal/services/igdb"
	"github.com/drzero42/nexorious/internal/services/romm"
	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

type Service struct {
	DB      *bun.DB
	Cipher  *crypto.Encrypter
	Base    string
	Catalog *igdb.Client
}

type connection struct {
	ID, UserID, BaseURL, CredentialsCipher            string
	ExternalAccountID, PhysicalCollectionID, Revision int
}

var ErrChanged = errors.New("RomM account or configuration changed")

func (s Service) Connect(ctx context.Context, user, token string, physical int) error {
	return s.connect(ctx, user, token, physical, true)
}

func (s Service) Test(ctx context.Context, user, token string, physical int) error {
	return s.connect(ctx, user, token, physical, false)
}

func (s Service) connect(ctx context.Context, user, token string, physical int, save bool) error {
	base := strings.TrimRight(s.Base, "/")
	if user == "" || physical < 0 || s.Cipher == nil {
		return romm.ErrConfig
	}
	client, err := romm.New(base, token)
	if err != nil {
		return err
	}
	account, err := client.Identity(ctx)
	if err != nil {
		return err
	}
	if !save {
		return nil
	}
	cipher, err := s.Cipher.Encrypt([]byte(token))
	if err != nil {
		return err
	}
	res, err := s.DB.NewRaw(`INSERT INTO retro_connections(id,user_id,provider,base_url,external_account_id,credentials_cipher,physical_collection_id)
 VALUES(?,?,'romm',?,?,?,NULLIF(?,0))
 ON CONFLICT(user_id,provider) DO UPDATE SET credentials_cipher=EXCLUDED.credentials_cipher,
 physical_collection_id=EXCLUDED.physical_collection_id,revision=retro_connections.revision+1
 WHERE retro_connections.base_url=EXCLUDED.base_url AND retro_connections.external_account_id=EXCLUDED.external_account_id`,
		uuid.NewString(), user, base, account, cipher, physical).Exec(ctx)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrChanged
	}
	return err
}

func (s Service) Sync(ctx context.Context, user string) error {
	var c connection
	err := s.DB.NewRaw(`SELECT id,user_id,base_url,external_account_id,credentials_cipher,
 COALESCE(physical_collection_id,0) AS physical_collection_id,revision
 FROM retro_connections WHERE user_id=? AND provider='romm'`, user).Scan(ctx, &c)
	if err != nil {
		return err
	}
	if strings.TrimRight(s.Base, "/") != c.BaseURL || s.Cipher == nil {
		return ErrChanged
	}
	plain, err := s.Cipher.Decrypt(c.CredentialsCipher)
	if err != nil {
		return romm.ErrConfig
	}
	client, err := romm.New(c.BaseURL, string(plain))
	if err != nil {
		return err
	}
	snapshot, err := client.Read(ctx, c.ExternalAccountID)
	if err != nil {
		return err
	}
	plans, err := s.resolve(ctx, c, snapshot)
	if err != nil {
		return err
	}
	return s.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockLibrary(ctx, tx, user); err != nil {
			return err
		}
		// A concurrent refresh, token rotation or account change invalidates this snapshot.
		res, err := tx.NewRaw(`UPDATE retro_connections SET revision=revision+1,last_success_at=now(),sessions_available=?
 WHERE id=? AND user_id=? AND revision=?`, snapshot.SessionsAvailable, c.ID, user, c.Revision).Exec(ctx)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrChanged
		}
		return persist(ctx, tx, c, snapshot, plans)
	})
}
