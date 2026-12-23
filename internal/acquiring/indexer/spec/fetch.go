package spec

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/platform/extract"
)

// Fetch gets the file a result links to. A link that is only a details page is opened and its download link found by the
// spec's selectors; a magnet link found there is the release itself, and comes back as its own bytes.
func (d *Driver) Fetch(ctx context.Context, link string) ([]byte, error) {
	download := d.spec.Download
	target := link
	if download != nil && (len(download.Selectors) > 0 || download.Infohash != nil || download.Before != nil) {
		resolved, err := d.resolveDownload(ctx, link, download)
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(resolved, "magnet:") {
			return []byte(resolved), nil
		}
		target = resolved
	}
	method := http.MethodGet
	if download != nil && strings.EqualFold(download.Method, "post") {
		method = http.MethodPost
	}
	var headers map[string][]string
	if download != nil {
		headers = download.Headers
	}
	answer, err := d.fetch(ctx, method, target, url.Values{}, headers)
	if err != nil {
		return nil, err
	}
	if answerIsHTML(answer.raw) {
		return nil, fmt.Errorf("spec: %s answered a web page, not a file: the sign-in may have ended", d.spec.ID)
	}
	return answer.raw, nil
}

// resolveDownload opens the details page and reads the file's address, or a torrent's hash, from it.
func (d *Driver) resolveDownload(ctx context.Context, link string, download *Download) (string, error) {
	variables := d.variables()
	variables.DownloadURI = downloadURI(link)
	readsBefore := download.Infohash != nil && download.Infohash.UseBeforeResponse == "true"
	var answer page
	if download.Before != nil && download.Before.Path != "" {
		var err error
		// A thank-you the site did not take is not worth the release; only one whose answer is read must work.
		if answer, err = d.askBefore(ctx, download, variables); err != nil && readsBefore {
			return "", err
		}
	}
	if len(download.Selectors) == 0 && download.Infohash == nil {
		return link, nil
	}
	if !readsBefore {
		var err error
		if answer, err = d.fetch(ctx, http.MethodGet, link, nil, download.Headers); err != nil {
			return "", err
		}
	}
	found, err := answer.document()
	if err != nil {
		return "", err
	}
	context := extract.FilterContext{Variables: variables, Now: d.clock.Now()}
	source := extract.HTMLNode{Selection: found.Selection}
	for _, selector := range download.Selectors {
		value, ok, err := extract.ReadField(source, withName(selector, "download"), context)
		if err != nil || !ok || value == "" {
			continue
		}
		if strings.HasPrefix(value, "magnet:") {
			return value, nil
		}
		return d.absolute(value), nil
	}
	if download.Infohash != nil && download.Infohash.Hash != nil {
		hash, ok, err := extract.ReadField(source, withName(*download.Infohash.Hash, "infohash"), context)
		if err == nil && ok && hash != "" {
			title := ""
			if download.Infohash.Title != nil {
				title, _, _ = extract.ReadField(source, withName(*download.Infohash.Title, "title"), context)
			}
			return indexer.Magnet(hash, title, nil), nil
		}
	}
	return "", fmt.Errorf("spec: %s: no download link found on the details page", d.spec.ID)
}

// askBefore makes the request a site wants before a download: a thank-you, or the one that answers with the hash.
func (d *Driver) askBefore(ctx context.Context, download *Download, variables *Variables) (page, error) {
	path, err := extract.Render(download.Before.Path, variables)
	if err != nil {
		return page{}, err
	}
	target, err := d.resolve(path)
	if err != nil {
		return page{}, err
	}
	inputs := url.Values{}
	for name, template := range download.Before.Inputs {
		value, err := extract.Render(template, variables)
		if err != nil {
			return page{}, err
		}
		inputs.Set(name, value)
	}
	if strings.EqualFold(download.Before.Method, "post") {
		return d.fetch(ctx, http.MethodPost, target, inputs, download.Headers)
	}
	return d.fetch(ctx, http.MethodGet, withQuery(target, d.encodeValues(inputs)), nil, download.Headers)
}

// downloadURI is a release's link as the templates name its parts, after .NET's Uri.
func downloadURI(link string) map[string]any {
	parts := map[string]any{"AbsoluteUri": link}
	parsed, err := url.Parse(link)
	if err != nil {
		return parts
	}
	query := map[string]string{}
	for name, values := range parsed.Query() {
		query[name] = values[0]
	}
	parts["AbsolutePath"], parts["PathAndQuery"], parts["Query"] = parsed.EscapedPath(), parsed.RequestURI(), query
	return parts
}

func withName(extractor Extractor, name string) Extractor {
	extractor.Name = name
	return extractor
}
