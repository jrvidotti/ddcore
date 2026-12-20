package engine

import (
	"context"
	"slices"
	"testing"
)

// The spaces around a typed text are not part of it (#196): a phone's keyboard
// adds one after each word it suggests. Those inside are. The Link search, the
// portal's (the same function), the global search and a tree's all agree.
func TestSearchOuterSpaces(t *testing.T) {
	e := setup(t)
	err := e.Run(context.Background(), "Admin", func(c *Ctx) error {
		for _, n := range []string{"Note Book", "Notebook"} {
			p, _ := c.NewDoc("Pessoa", Doc{"nome": n})
			if _, err := c.Insert(p, SaveOpts{}); err != nil {
				return err
			}
		}
		for _, tc := range []struct {
			txt  string
			want []string
		}{
			{"noteb", []string{"Notebook"}},
			{"noteb ", []string{"Notebook"}},
			{" noteb", []string{"Notebook"}},
			{"\t noteb \n", []string{"Notebook"}},
			{"note b ", []string{"Note Book"}},
			{"note  b", nil},
			{"notebook ", []string{"Notebook"}},
			{"", []string{"Note Book", "Notebook"}},
			{"   ", []string{"Note Book", "Notebook"}},
		} {
			rows, err := c.LinkSearch("Pessoa", tc.txt, nil, 20)
			if err != nil {
				return err
			}
			var got []string
			for _, r := range rows {
				got = append(got, r["id"].(string))
			}
			slices.Sort(got) // the database's collation orders them
			if !slices.Equal(got, tc.want) {
				t.Errorf("LinkSearch(%q) = %v, want %v", tc.txt, got, tc.want)
			}
		}
		hits, err := c.GlobalSearch(" noteb ", 10)
		if err != nil {
			return err
		}
		if len(hits) != 1 || hits[0].ID != "Notebook" {
			t.Errorf("GlobalSearch = %v", hits)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	tree := setupTree(t)
	seedTree(t, tree)
	err = tree.Run(context.Background(), "Admin", func(c *Ctx) error {
		res, err := c.TreeChildren("Test Territory", "", TreeArgs{Search: " pr ", OrderBy: "title asc"})
		if err != nil {
			return err
		}
		if got := treeIDs(res); got != "Brazil,PR*,South,World" {
			t.Errorf("tree search = %s", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
