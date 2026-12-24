`go run ./tools/dataccimage` puts `datacc.tar` and `datacc.json` here: the newest published image of datacc
(`getccapps/datacc:latest`), for this computer's architecture, and its version. The desktop app carries it inside its
executable (`internal/explorer/datacc_versions.go`), so that PostgreSQL and Redis open without internet too. It is not
committed: run the command before building the desktop app. A build without it works, and downloads datacc when needed.
