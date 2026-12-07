package research

import "testing"

func referenceCases() []apiCase {
	return []apiCase{
		{name: "wikipedia", search: searchWikipedia, fixture: "wikipedia.json", query: Search{Query: "rust borrow checker"}, count: 2,
			host: "en.wikipedia.org", path: "/w/api.php",
			params: map[string]string{"action": "query", "list": "search", "srsearch": "rust borrow checker", "srlimit": "2", "format": "json"},
			want: []Source{
				{Provider: "wikipedia", Kind: "encyclopedia article", Title: "Rust (programming language)", URL: "https://en.wikipedia.org/wiki/Rust_(programming_language)",
					Summary: "Wikipedia contributors · CC BY-SA 4.0 (https://creativecommons.org/licenses/by-sa/4.0/) · prevented by the borrow checker, which tracks the object lifetime of references at compile tim"},
				{Provider: "wikipedia", Kind: "encyclopedia article", Title: "Rust syntax", URL: "https://en.wikipedia.org/wiki/Rust_syntax",
					Summary: "Wikipedia contributors · CC BY-SA 4.0 (https://creativecommons.org/licenses/by-sa/4.0/) · (\"r: {}\", r); // | | // | | // -+ | } // ------------------+ The borrow checker in t"},
			}},
		{name: "wikipedia with dates finds nothing", search: searchWikipedia, query: Search{Query: "x", Since: "2020-01-01"}, count: 2, noCall: true},
		{name: "wiktionary", search: searchWiktionary, fixture: "wiktionary.json", query: Search{Query: "ephemeral"}, count: 2,
			host: "en.wiktionary.org", path: "/w/api.php", params: map[string]string{"srsearch": "ephemeral", "srlimit": "2"},
			want: []Source{
				{Provider: "wiktionary", Kind: "dictionary entry", Title: "ephemeral", URL: "https://en.wiktionary.org/wiki/ephemeral",
					Summary: "Wiktionary contributors · CC BY-SA 4.0 (https://creativecommons.org/licenses/by-sa/4.0/) · in ephemeral lakes and streams in Oligocene and early Miocene time. bovine ephemeral fever"},
				{Provider: "wiktionary", Kind: "dictionary entry", Title: "ephemeral fever", URL: "https://en.wiktionary.org/wiki/ephemeral_fever",
					Summary: "Wiktionary contributors · CC BY-SA 4.0 (https://creativecommons.org/licenses/by-sa/4.0/) · ephemeral fever (uncountable) Ellipsis of bovine ephemeral fever. fever"},
			}},
		{name: "wikibooks", search: searchWikibooks, fixture: "wikibooks.json", query: Search{Query: "python programming"}, count: 2,
			host: "en.wikibooks.org", path: "/w/api.php", params: map[string]string{"srsearch": "python programming"},
			want: []Source{
				{Provider: "wikibooks", Kind: "open textbook", Title: "Python Programming", URL: "https://en.wikibooks.org/wiki/Python_Programming",
					Summary: "Wikibooks contributors · CC BY-SA 4.0 (https://creativecommons.org/licenses/by-sa/4.0/) · This book describes Python, an open-source general-purpose interpreted programming language av"},
				{Provider: "wikibooks", Kind: "open textbook", Title: "Python Programming/Creating Python Programs", URL: "https://en.wikibooks.org/wiki/Python_Programming/Creating_Python_Programs",
					Summary: "Wikibooks contributors · CC BY-SA 4.0 (https://creativecommons.org/licenses/by-sa/4.0/) · Welcome to Python! This tutorial will show you how to start writing programs."},
			}},
		{name: "wikinews", search: searchWikinews, fixture: "wikinews.json", query: Search{Query: "election"}, count: 2,
			host: "en.wikinews.org", path: "/w/api.php", params: map[string]string{"srsearch": "election"},
			want: []Source{
				{Provider: "wikinews", Kind: "news article", Title: "Results to be announced in the New Zealand 2005 General Election", URL: "https://en.wikinews.org/wiki/Results_to_be_announced_in_the_New_Zealand_2005_General_Election",
					Summary: "Wikinews contributors · CC BY 2.5 (https://creativecommons.org/licenses/by/2.5/) · under an hour to go until polls close in the 2005 New Zealand General Election. Both National leader Don Brash and the Prime Mi"},
				{Provider: "wikinews", Kind: "news article", Title: "Results of the 2005 New Zealand General Election", URL: "https://en.wikinews.org/wiki/Results_of_the_2005_New_Zealand_General_Election",
					Summary: "Wikinews contributors · CC BY 2.5 (https://creativecommons.org/licenses/by/2.5/) · (19:00 NZST, local time), the polls closed in the New Zealand general election, 2005. Labour- has won 50 seats and National Par"},
			}},
		{name: "wikinews with dates finds nothing", search: searchWikinews, query: Search{Query: "election", Since: "2005-01-01"}, count: 2, noCall: true},
		{name: "wikidata", search: searchWikidata, fixture: "wikidata.json", query: Search{Query: "alan turing"}, count: 2,
			host: "www.wikidata.org", path: "/w/api.php", params: map[string]string{"action": "wbsearchentities", "search": "alan turing", "language": "en", "limit": "2"},
			want: []Source{
				{Provider: "wikidata", Kind: "entity", Title: "Alan Turing", URL: "https://www.wikidata.org/wiki/Q7251", Summary: "English computer scientist (1912–1954)"},
				{Provider: "wikidata", Kind: "entity", Title: "Alan Turing: The Enigma", URL: "https://www.wikidata.org/wiki/Q34308373", Summary: "biography by Andrew Hodges"},
			}},
		{name: "wikidata with dates finds nothing", search: searchWikidata, query: Search{Query: "x", Until: "2020-01-01"}, count: 2, noCall: true},
		{name: "openlibrary", search: searchOpenLibrary, fixture: "openlibrary.json", query: Search{Query: "dune herbert"}, count: 2,
			host: "openlibrary.org", path: "/search.json", params: map[string]string{"q": "dune herbert", "limit": "2", "fields": "key,title,first_publish_year,author_name"},
			want: []Source{
				{Provider: "openlibrary", Kind: "book", Title: "Dune", URL: "https://openlibrary.org/works/OL893414W", Date: "1965", Summary: "Frank Herbert"},
				{Provider: "openlibrary", Kind: "book", Title: "Dune Messiah", URL: "https://openlibrary.org/works/OL893461W", Date: "1969", Summary: "Frank Herbert"},
			}},
		{name: "openlibrary dated", search: searchOpenLibrary, fixture: "openlibrary.json", query: Search{Query: "dune", Since: "1960-01-01", Until: "1970-12-31"}, count: 2,
			host: "openlibrary.org", path: "/search.json", params: map[string]string{"q": "dune first_publish_year:[1960 TO 1970]"},
			want: []Source{
				{Provider: "openlibrary", Kind: "book", Title: "Dune", URL: "https://openlibrary.org/works/OL893414W", Date: "1965", Summary: "Frank Herbert"},
				{Provider: "openlibrary", Kind: "book", Title: "Dune Messiah", URL: "https://openlibrary.org/works/OL893461W", Date: "1969", Summary: "Frank Herbert"},
			}},
		{name: "archive", search: searchInternetArchive, fixture: "archive.json", query: Search{Query: "moon landing"}, count: 2,
			host: "archive.org", path: "/advancedsearch.php", params: map[string]string{"q": "moon landing", "rows": "2", "output": "json"},
			want: []Source{
				{Provider: "archive", Kind: "archived item", Title: "An Owen Benjamin and Nimmer Update", URL: "https://archive.org/details/youtube-SHM6rYEkewU", Date: "2019-01-30"},
				{Provider: "archive", Kind: "archived item", Title: "Washington Journal Clifford Young : CSPAN2 : July 12, 2019 4:45pm-5:25pm EDT", URL: "https://archive.org/details/CSPAN2_20190712_204500_Washington_Journal_Clifford_Young", Date: "2019-07-12"},
			}},
		{name: "archive dated", search: searchInternetArchive, fixture: "archive.json", query: Search{Query: "moon", Since: "2019-01-01", Until: "2019-12-31"}, count: 2,
			host: "archive.org", path: "/advancedsearch.php", params: map[string]string{"q": "(moon) AND date:[2019-01-01 TO 2019-12-31]"},
			want: []Source{
				{Provider: "archive", Kind: "archived item", Title: "An Owen Benjamin and Nimmer Update", URL: "https://archive.org/details/youtube-SHM6rYEkewU", Date: "2019-01-30"},
				{Provider: "archive", Kind: "archived item", Title: "Washington Journal Clifford Young : CSPAN2 : July 12, 2019 4:45pm-5:25pm EDT", URL: "https://archive.org/details/CSPAN2_20190712_204500_Washington_Journal_Clifford_Young", Date: "2019-07-12"},
			}},
	}
}

func TestReferenceSources(t *testing.T) {
	runAPICases(t, referenceCases())
}

func TestReferenceSourceFailures(t *testing.T) {
	runAPIFailures(t, referenceCases())
}
