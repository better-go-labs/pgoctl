package artifact

// MaxZipEntrySize exposes the per-entry decompression limit for tests so they
// can lower it without allocating huge buffers.
var MaxZipEntrySize = &maxZipEntrySize

// Upload exposes upload for the external test package.
var Upload = upload

// ExtractBackendIDs exposes extractBackendIDs for the external test package.
var ExtractBackendIDs = extractBackendIDs

// ResultsOrigin exposes resultsOrigin for the external test package.
var ResultsOrigin = resultsOrigin

// PostJSON exposes postJSON for the external test package.
var PostJSON = postJSON

// PutBlob exposes putBlob for the external test package.
var PutBlob = putBlob
