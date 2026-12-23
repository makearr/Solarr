package indexer

import (
	"context"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
)

// capsXML is one t=caps response (Newznab shape, shared by Torznab, ADR-43); only the fields read are declared.
type capsXML struct {
	XMLName    xml.Name          `xml:"caps"`
	Searching  capsSearchingXML  `xml:"searching"`
	Categories capsCategoriesXML `xml:"categories"`
}

type capsSearchingXML struct {
	Search      capsFunctionXML `xml:"search"`
	TVSearch    capsFunctionXML `xml:"tv-search"`
	MovieSearch capsFunctionXML `xml:"movie-search"`
	MusicSearch capsFunctionXML `xml:"music-search"`
	BookSearch  capsFunctionXML `xml:"book-search"`
	AudioSearch capsFunctionXML `xml:"audio-search"`
}

type capsFunctionXML struct {
	Available       string `xml:"available,attr"`
	SupportedParams string `xml:"supportedParams,attr"`
}

func (f capsFunctionXML) toSearchFunction() SearchFunction {
	var params []string
	if f.SupportedParams != "" {
		for param := range strings.SplitSeq(f.SupportedParams, ",") {
			params = append(params, strings.TrimSpace(param))
		}
	}
	return SearchFunction{Available: f.Available == "yes", SupportedParams: params}
}

type capsCategoriesXML struct {
	Category []capsCategoryXML `xml:"category"`
}

type capsCategoryXML struct {
	ID     string            `xml:"id,attr"`
	Name   string            `xml:"name,attr"`
	Subcat []capsCategoryXML `xml:"subcat"`
}

func (c capsCategoryXML) toCategory() Category {
	id, _ := strconv.Atoi(c.ID)
	category := Category{ID: id, Name: c.Name}
	for _, sub := range c.Subcat {
		category.Subcategories = append(category.Subcategories, sub.toCategory())
	}
	return category
}

// Capabilities fetches and parses t=caps; ADR-43 takes categories from the response, never assumed.
func (c Client) Capabilities(ctx context.Context) (Capabilities, error) {
	requestURL := c.apiURL("caps", nil)
	body, err := c.getBody(ctx, requestURL)
	if err != nil {
		return Capabilities{}, fmt.Errorf("indexer: fetch capabilities: %w", err)
	}

	var parsed capsXML
	if err := DecodeXML(body, &parsed); err != nil {
		return Capabilities{}, fmt.Errorf("indexer: parse capabilities: %w", answerError(body, err))
	}

	categories := make([]Category, len(parsed.Categories.Category))
	for i, category := range parsed.Categories.Category {
		categories[i] = category.toCategory()
	}

	return Capabilities{
		Categories: categories,
		Search: map[string]SearchFunction{
			"search":       parsed.Searching.Search.toSearchFunction(),
			"tv-search":    parsed.Searching.TVSearch.toSearchFunction(),
			"movie-search": parsed.Searching.MovieSearch.toSearchFunction(),
			"music-search": parsed.Searching.MusicSearch.toSearchFunction(),
			"book-search":  parsed.Searching.BookSearch.toSearchFunction(),
			"audio-search": parsed.Searching.AudioSearch.toSearchFunction(),
		},
	}, nil
}
