package code

// ExtractorVersion is part of every gather's tree signature. Bump it in the
// same change that alters what any extractor emits for an unchanged file:
// without the bump an upgraded binary skips the unchanged tree and users never
// see the fix.
const ExtractorVersion = 1
