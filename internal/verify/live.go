package verify

// liveSuite covered the suites that need running services. They ran
// internal/m2 and internal/shadow, both retired by the owner. Report that
// instead of passing on what the offline checks saw.
func liveSuite(name string, o options, f files) {
	if o.driver == "" {
		blocked(map[string]string{"database": "database_driver_unavailable", "authority": "authority_driver_unavailable", "integration": "sandbox_driver_unavailable"}[name])
	}
	if o.driver != "docker-local" {
		blocked("isolated_driver_required")
	}
	require(digest(f["SHA256SUMS"]) == manifestPin && manifest(f, "") == 1297, "edition_manifest")
	blocked("driver_retired")
}
