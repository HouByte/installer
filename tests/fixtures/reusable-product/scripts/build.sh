#!/bin/sh
set -eu

mkdir -p tests/fixtures/reusable-product/build
printf 'reusable-smoke\n' > tests/fixtures/reusable-product/build/app
chmod 755 tests/fixtures/reusable-product/build/app
