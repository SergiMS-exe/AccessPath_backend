package repositories_test

import (
	"context"
	"testing"

	"accesspath/internal/repositories"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSitemap_OnlyVerifiedPlacesWithRealData(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	uid := newUser(t, pool)

	var crit int64
	require.NoError(t, pool.QueryRow(ctx, `SELECT id FROM criterion LIMIT 1`).Scan(&crit))
	mk := func(name, status string, published bool, withData bool) int64 {
		var id int64
		require.NoError(t, pool.QueryRow(ctx,
			`INSERT INTO place(name,latitude,longitude,created_by,moderation_status,published) VALUES ($1,43,-5,$2,$3,$4) RETURNING id`,
			name, uid, status, published).Scan(&id))
		t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM place WHERE id=$1`, id) })
		if withData {
			_, err := pool.Exec(ctx, `INSERT INTO place_criterion_cache(place_id,criterion_id,n_yes) VALUES ($1,$2,1)`, id, crit)
			require.NoError(t, err)
		}
		return id
	}
	ok := mk("ok", "verified", true, true)
	pending := mk("pend", "pending", true, true)
	rejected := mk("rej", "rejected", true, true)
	nodata := mk("nodata", "verified", true, false)
	unpub := mk("unpub", "verified", false, true)

	list, err := repositories.NewSitemapRepository(pool).List(ctx, 5000, 0, 0)
	require.NoError(t, err)
	ids := map[int64]bool{}
	for _, e := range list {
		ids[e.ID] = true
	}
	assert.True(t, ids[ok])
	for _, bad := range []int64{pending, rejected, nodata, unpub} {
		assert.False(t, ids[bad], "no debe indexarse el lugar %d", bad)
	}
}
