# tiny-sftp

Petit serveur SFTP en Go.

Run `tiny-sftp -config <path>` with a JSON configuration containing `root`,
`authorized_keys`, and `host_key`. The optional `listen` address defaults to
`127.0.0.1:2022`.

The server accepts SSH authentication with keys from `authorized_keys` and
refuses all channels and forwarding requests. Stop it with SIGINT or SIGTERM.
