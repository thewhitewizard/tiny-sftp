# tiny-sftp

Petit serveur SFTP en Go.

## Layout

- `cmd/tiny-sftp/`: entry point, kept thin.
- `internal/`: the code. Packages are created as features arrive.
- `acceptance/`: black-box acceptance tests through the public entry points. Written by the tests worker only.

## Dependencies

Pre-approved dependencies (no owner go needed, policy `new-dependency` does not apply to them):
- `golang.org/x/crypto`
- `github.com/pkg/sftp`

Any other dependency needs the owner's go.

## Rules

- Unit tests sit next to the code (`*_test.go`), table-driven when there are several cases.
- Commands, lanes and size limits: `.orca-team.yml`.
- Code, comments, commits and PRs in English.
