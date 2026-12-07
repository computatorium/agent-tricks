package research

import "testing"

func governmentCases() []apiCase {
	fed := []Source{
		{Provider: "federalregister", Kind: "federal register notice", Title: "NIST Artificial Intelligence Consortium", URL: "https://www.federalregister.gov/documents/2026/05/29/2026-10779/nist-artificial-intelligence-consortium", Date: "2026-05-29",
			Summary: "The National Institute of Standards and Technology (NIST), an agency of the United States Department of Commerce, previously announced the formation of the Artificial Intelligence Safety Institute Con"},
		{Provider: "federalregister", Kind: "federal register notice", Title: "Policy Statement Concerning the Suppression of Accuracy in Artificial Intelligence Systems", URL: "https://www.federalregister.gov/documents/2026/07/07/2026-13628/policy-statement-concerning-the-suppression-of-accuracy-in-artificial-intelligence-systems", Date: "2026-07-07",
			Summary: "The Federal Trade Commission (\"Commission\") is proposing a policy statement regarding the application of the prohibition on deceptive acts or practices in section 5 of the Federal Trade Commission Act"},
	}
	nvd := []Source{
		{Provider: "nvd", Kind: "vulnerability record", Title: "CVE-2010-3864", URL: "https://nvd.nist.gov/vuln/detail/CVE-2010-3864", Date: "2010-11-17",
			Summary: "Multiple race conditions in ssl/t1_lib.c in OpenSSL 0.9.8f through 0.9.8o, 1.0.0, and 1.0.0a, when multi-threading and internal caching are enabled on a TLS server, might allow remote attackers to execute arbitrary code via client data that triggers a heap-based buffer overflow, related to (1) the T\u2026"},
		{Provider: "nvd", Kind: "vulnerability record", Title: "CVE-2016-2177", URL: "https://nvd.nist.gov/vuln/detail/CVE-2016-2177", Date: "2016-06-20",
			Summary: "OpenSSL through 1.0.2h incorrectly uses pointer arithmetic for heap-buffer boundary checks, which might allow remote attackers to cause a denial of service (integer overflow and application crash) or possibly have unspecified other impact by leveraging unexpected malloc behavior, related to s3_srvr.\u2026"},
	}
	return []apiCase{
		{name: "federalregister", search: searchFederalRegister, fixture: "federalregister.json", query: Search{Query: "artificial intelligence"}, count: 2,
			host: "www.federalregister.gov", path: "/api/v1/documents.json", params: map[string]string{"conditions[term]": "artificial intelligence", "per_page": "2", "order": "relevance"}, want: fed},
		{name: "federalregister dated", search: searchFederalRegister, fixture: "federalregister.json", query: Search{Query: "artificial intelligence", Since: "2026-01-01", Until: "2026-12-31"}, count: 2,
			host: "www.federalregister.gov", path: "/api/v1/documents.json", params: map[string]string{"conditions[publication_date][gte]": "2026-01-01", "conditions[publication_date][lte]": "2026-12-31"}, want: fed},
		{name: "nvd", search: searchNVD, fixture: "nvd.json", query: Search{Query: "openssl heap overflow"}, count: 2,
			host: "services.nvd.nist.gov", path: "/rest/json/cves/2.0", params: map[string]string{"keywordSearch": "openssl heap overflow", "resultsPerPage": "2"}, want: nvd},
		{name: "nvd dated is filtered here", search: searchNVD, fixture: "nvd.json", query: Search{Query: "openssl", Since: "2015-01-01", Until: "2016-12-31"}, count: 2,
			host: "services.nvd.nist.gov", path: "/rest/json/cves/2.0", params: map[string]string{"keywordSearch": "openssl"}, want: nvd[1:]},
	}
}

func TestGovernmentSources(t *testing.T) {
	runAPICases(t, governmentCases())
}

func TestGovernmentSourceFailures(t *testing.T) {
	runAPIFailures(t, governmentCases())
}
