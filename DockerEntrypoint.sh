#!/bin/sh
set -eu

exec "${@:-/opt/firehawk-vpn/firehawk-vpn}"
