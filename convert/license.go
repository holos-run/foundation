package convert

import (
	"context"
	"fmt"

	"github.com/holos-run/foundation"
)

// licenseFiles returns the license files of the package, by path. A package is
// a work of Holos made from a work of upstream, so it has the license of both.
func licenseFiles(ctx context.Context, u Upstream) (map[string][]byte, error) {
	license, err := fetch(ctx, u.expand(u.License.URL), u.License.SHA256)
	if err != nil {
		return nil, fmt.Errorf("upstream's license: %w", err)
	}
	notice := fmt.Sprintf("%s\nHolos made this package from %s\nand changed it. The license of that file is in upstream/LICENSE.\n",
		foundation.Notice, u.url())
	files := map[string][]byte{
		"LICENSE":          foundation.License,
		"upstream/LICENSE": license,
	}
	if u.Notice != nil {
		if files["upstream/NOTICE"], err = fetch(ctx, u.expand(u.Notice.URL), u.Notice.SHA256); err != nil {
			return nil, fmt.Errorf("upstream's notice: %w", err)
		}
		notice += "Its notice is in upstream/NOTICE.\n"
	}
	files["NOTICE"] = []byte(notice)
	return files, nil
}
