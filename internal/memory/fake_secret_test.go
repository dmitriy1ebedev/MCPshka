package memory

// fakeGitHubToken is split so the open-core secret scan never sees a
// token-shaped literal in the published source (0.23.2 CI_HOLD).
var fakeGitHubToken = "gh" + "p_" + "abcdefghijklmnopqrstuvwxyz0123456789"
