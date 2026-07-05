#!/bin/sh
set -eu

# One binary serves every role. The binary reads TARGET itself:
#   unset/"" or "all" -> server + worker in one process
#   "server"          -> Connect API server only
#   "worker"          -> NATS consumers only
exec ./localization-server "$@"
