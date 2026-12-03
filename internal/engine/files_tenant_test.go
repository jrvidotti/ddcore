package engine

import (
	"context"
	"testing"
)

// Storage keys carry no tenant, and a File row is what authorizes its bytes:
// /private/files serves a file to the owner of its row, and deleting the row
// deletes the bytes. A row in one tenant naming another tenant's url would do
// both to that tenant's file, so it cannot be written.
func TestFile_CannotClaimAnotherTenantsURL(t *testing.T) {
	e := setupTenancy(t)
	const url = "/private/files/alfa-secret.pdf"
	inTenant(t, e, tenantA, func(c *Ctx) error {
		return insertDoc(c, "File", Doc{"file_name": "secret.pdf", "file_url": url, "is_private": true})
	})

	// an ordinary user of the other tenant, through the generic insert
	err := e.Run(WithTenant(context.Background(), tenantB), userB, func(c *Ctx) error {
		return insertDoc(c, "File", Doc{"file_name": "mine.pdf", "file_url": url, "is_private": true})
	})
	wantStatus(t, err, 403)

	// nor the platform space, nor an Admin entered in the tenant
	wantStatus(t, e.Run(context.Background(), "Admin", func(c *Ctx) error {
		return insertDoc(c, "File", Doc{"file_name": "mine.pdf", "file_url": url})
	}), 403)

	// a url nobody holds is still anyone's to upload under
	inTenant(t, e, tenantB, func(c *Ctx) error {
		return insertDoc(c, "File", Doc{"file_name": "own.pdf", "file_url": "/private/files/beta-own.pdf"})
	})
}

// Once written, a File's url does not move: re-pointing a row at another file
// would hand its owner that file.
func TestFile_URLIsSetOnce(t *testing.T) {
	e := setupTenancy(t)
	var id string
	inTenant(t, e, tenantB, func(c *Ctx) error {
		d, err := c.Insert(Doc{"doctype": "File", "file_name": "own.pdf", "file_url": "/private/files/beta-own.pdf"}, SaveOpts{})
		if err == nil {
			id = d.ID()
		}
		return err
	})
	err := e.Run(WithTenant(context.Background(), tenantB), "Admin", func(c *Ctx) error {
		return c.SetValue("File", id, Doc{"file_url": "/private/files/alfa-secret.pdf"})
	})
	if err == nil {
		t.Fatal("a File's url was changed after it was written")
	}
}
