package main

// catalogCommands is how each server of the Language Servers page's catalog is started, by its
// program: mason-registry names a package's programs but not their arguments. The defaults
// (servers) and the README's alternatives have theirs; these are the rest of the registry's
// servers for our languages, so the page can install and use them too. The commands are
// nvim-lspconfig's (lsp/NAME.lua at 82a7c21, 2027-01-01) where it has the server, else the
// server's own documentation. Every program here is on extension.ini's run list
// (TestRunListNamesEveryServer). A registry server with no command here stays "unsupported".
//
// A language has one server of its own. besideServers are the ones that only lint, spell-check or
// format: the page installs them into lsp.ini's [extra], where they run beside the language's own
// server and add their problems and fixes (extras.go). The others replace it.
var besideServers = map[string]bool{
	"oxlint": true, "biome": true, "vscode-eslint-language-server": true, "quick-lint-js": true,
	"rubocop": true, "tflint": true, "golangci-lint-langserver": true, "harper-ls": true,
	"codebook-lsp": true, "ast-grep": true, "snyk": true, "spectral-language-server": true,
	"stylua": true,
}

var catalogCommands = map[string][]string{
	"ast-grep":                      {"ast-grep", "lsp"},
	"bacon-ls":                      {"bacon-ls"},
	"biome":                         {"biome", "lsp-proxy"},
	"circleci-yaml-language-server": {"circleci-yaml-language-server", "--stdio"},
	"clice":                         {"clice", "serve"},
	"codebook-lsp":                  {"codebook-lsp", "serve"},
	"css-variables-language-server": {"css-variables-language-server", "--stdio"},
	"csskit":                        {"csskit", "lsp"},
	"cssmodules-language-server":    {"cssmodules-language-server"},
	"dexter":                        {"dexter", "lsp"},
	"djls":                          {"djls", "serve"},
	"djlsp":                         {"djlsp"},
	"emmylua_ls":                    {"emmylua_ls"},
	"expert":                        {"expert", "--stdio"},
	"gh-actions-language-server":    {"gh-actions-language-server", "--stdio"},
	"gitlab-ci-ls":                  {"gitlab-ci-ls"},
	"glint-language-server":         {"glint-language-server"},
	"golangci-lint-langserver":      {"golangci-lint-langserver"},
	"harper-ls":                     {"harper-ls", "--stdio"},
	"herb-language-server":          {"herb-language-server", "--stdio"},
	"hydra-lsp":                     {"hydra-lsp"},
	"intellij-server":               {"intellij-server", "--stdio"},
	"lexical":                       {"lexical"},
	"lwc-language-server":           {"lwc-language-server", "--stdio"},
	"ms-terraform-lsp":              {"ms-terraform-lsp", "serve"},
	"mutt-language-server":          {"mutt-language-server"},
	"nextls":                        {"nextls", "--stdio"},
	"nxls":                          {"nxls", "--stdio"},
	"oxlint":                        {"oxlint", "--lsp"},
	"pylyzer":                       {"pylyzer", "--server"},
	"pyre":                          {"pyre", "persistent"},
	"pyrefly":                       {"pyrefly", "lsp"},
	"pytest-language-server":        {"pytest-language-server"},
	"quick-lint-js":                 {"quick-lint-js", "--lsp-server"},
	"rnix-lsp":                      {"rnix-lsp"},
	"rubocop":                       {"rubocop", "--lsp"},
	"rust-glancer":                  {"rust-glancer", "lsp"},
	"sith-lsp":                      {"sith-lsp"},
	"snyk":                          {"snyk", "language-server", "-l", "info"},
	"sourcery":                      {"sourcery", "lsp"},
	"spectral-language-server":      {"spectral-language-server", "--stdio"},
	"srb":                           {"srb", "tc", "--lsp"},
	"steep":                         {"steep", "langserver"},
	"stimulus-language-server":      {"stimulus-language-server", "--stdio"},
	"stree":                         {"stree", "lsp"},
	"stylua":                        {"stylua", "--lsp"},
	"superhtml":                     {"superhtml", "lsp"},
	"symfony-lsp":                   {"symfony-lsp"},
	"tailwindcss-language-server":   {"tailwindcss-language-server", "--stdio"},
	"templ":                         {"templ", "lsp"},
	"tflint":                        {"tflint", "--langserver"},
	"tsc":                           {"tsc", "--lsp", "--stdio"},
	"tsgo":                          {"tsgo", "--lsp", "--stdio"},
	"twiggy-language-server":        {"twiggy-language-server", "--stdio"},
	"unocss-language-server":        {"unocss-language-server", "--stdio"},
	"vectorcode-server":             {"vectorcode-server"},
	"vscode-eslint-language-server": {"vscode-eslint-language-server", "--stdio"},
	"vscode-home-assistant":         {"vscode-home-assistant", "--stdio"},
	"zuban":                         {"zuban", "server"},
}
