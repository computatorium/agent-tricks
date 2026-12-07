package research

import "testing"

func packageCases() []apiCase {
	gitlab := []Source{{Provider: "gitlab", Kind: "repository", Title: "NeonatoX Sources / libfyaml", URL: "https://gitlab.com/neonatox-sources/libfyaml", Date: "2026-11-19", Summary: "Fully feature complete YAML parser and emitter."}}
	npm := []Source{
		{Provider: "npm", Kind: "JavaScript package", Title: "yaml-eslint-parser 2.1.0", URL: "https://www.npmjs.com/package/yaml-eslint-parser", Date: "2026-07-08", Summary: "A YAML parser that produces output compatible with ESLint"},
		{Provider: "npm", Kind: "JavaScript package", Title: "node-yaml 4.0.1", URL: "https://www.npmjs.com/package/node-yaml", Date: "2019-07-09", Summary: "A wrapper for js-yaml parser"},
	}
	crates := []Source{
		{Provider: "crates", Kind: "Rust crate", Title: "rlsp-yaml-parser 0.11.3", URL: "https://crates.io/crates/rlsp-yaml-parser", Date: "2026-10-29", Summary: "Spec-faithful streaming YAML 1.2 parser"},
		{Provider: "crates", Kind: "Rust crate", Title: "ryl-yaml-parser 0.1.3", URL: "https://crates.io/crates/ryl-yaml-parser", Date: "2026-11-17", Summary: "The YAML parser behind ryl: events with spans, comments and style, in pure Rust"},
	}
	maven := []Source{
		{Provider: "maven", Kind: "Java library", Title: "io.github.qsy7.java.dependencies:jackson-yaml 0.3.3", URL: "https://central.sonatype.com/artifact/io.github.qsy7.java.dependencies/jackson-yaml/0.3.3", Date: "2024-01-13"},
		{Provider: "maven", Kind: "Java library", Title: "com.fasterxml.jackson.dataformat:jackson-dataformat-yaml 2.19.0", URL: "https://central.sonatype.com/artifact/com.fasterxml.jackson.dataformat/jackson-dataformat-yaml/2.19.0", Date: "2025-04-25"},
	}
	docker := []Source{
		{Provider: "dockerhub", Kind: "container image", Title: "postgres", URL: "https://hub.docker.com/_/postgres", Summary: "official image · The PostgreSQL object-relational database system provides reliability and data integrity."},
		{Provider: "dockerhub", Kind: "container image", Title: "cimg/postgres", URL: "https://hub.docker.com/r/cimg/postgres"},
	}
	return []apiCase{
		{name: "gitlab", search: searchGitLab, fixture: "gitlab.json", query: Search{Query: "yaml parser"}, count: 2,
			host: "gitlab.com", path: "/api/v4/projects", params: map[string]string{"search": "yaml parser", "per_page": "2"}, want: gitlab},
		{name: "gitlab dated", search: searchGitLab, fixture: "gitlab.json", query: Search{Query: "yaml parser", Since: "2026-01-01", Until: "2026-12-31"}, count: 2,
			host: "gitlab.com", path: "/api/v4/projects", params: map[string]string{"last_activity_after": "2026-01-01T00:00:00Z", "last_activity_before": "2026-12-31T23:59:59Z"}, want: gitlab},
		{name: "npm", search: searchNPM, fixture: "npm.json", query: Search{Query: "yaml parser"}, count: 2,
			host: "registry.npmjs.org", path: "/-/v1/search", params: map[string]string{"text": "yaml parser", "size": "2"}, want: npm},
		{name: "npm dated", search: searchNPM, fixture: "npm.json", query: Search{Query: "yaml parser", Until: "2020-12-31"}, count: 2,
			host: "registry.npmjs.org", path: "/-/v1/search", want: npm[1:]},
		{name: "crates", search: searchCrates, fixture: "crates.json", query: Search{Query: "yaml parser"}, count: 2,
			host: "crates.io", path: "/api/v1/crates", params: map[string]string{"q": "yaml parser", "per_page": "2"}, want: crates},
		{name: "crates dated", search: searchCrates, fixture: "crates.json", query: Search{Query: "yaml parser", Since: "2026-11-01"}, count: 2,
			host: "crates.io", path: "/api/v1/crates", want: crates[1:]},
		{name: "maven", search: searchMaven, fixture: "maven.json", query: Search{Query: "jackson yaml"}, count: 2,
			host: "search.maven.org", path: "/solrsearch/select", params: map[string]string{"q": "jackson yaml", "rows": "2", "wt": "json"}, want: maven},
		{name: "maven dated", search: searchMaven, fixture: "maven.json", query: Search{Query: "jackson yaml", Since: "2025-01-01"}, count: 2,
			host: "search.maven.org", path: "/solrsearch/select", want: maven[1:]},
		{name: "dockerhub", search: searchDockerHub, fixture: "dockerhub.json", query: Search{Query: "postgres"}, count: 2,
			host: "hub.docker.com", path: "/v2/search/repositories/", params: map[string]string{"query": "postgres", "page_size": "2"}, want: docker},
		{name: "dockerhub with dates finds nothing", search: searchDockerHub, query: Search{Query: "postgres", Since: "2020-01-01"}, count: 2, noCall: true},
	}
}

func TestPackageSources(t *testing.T) {
	runAPICases(t, packageCases())
}

func TestPackageSourceFailures(t *testing.T) {
	runAPIFailures(t, packageCases())
}
