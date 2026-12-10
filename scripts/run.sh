#!/bin/bash

set -Eeuo pipefail

# Check if number of arguments is at least 4
if [ $# -lt 4 ]
then
  echo 'At least four arguments must be specified: Digitalocean token, registry name, max image count, maximum percentage allowed, and optionally wait period in minutes (default: 5).'
  exit
fi

# Save arguments to variables
TOKEN=$1
REGISTRY=$2
COUNT=$3
PERCENTAGE_THRESHOLD=$4
WAIT_PERIOD=${5:-10}
CLEANUP_ENABLED=${6:-true}
# Optional seventh argument: the repositories to clean, comma-separated (default: all)

# Check if the first argument is a string
case $TOKEN in
    ''|*[!a-zA-Z0-9]*) echo 'First argument must be a string' ;;
    *);;
esac

# Check if the second argument is a string
case $REGISTRY in
    ''|*[!a-zA-Z]*) echo 'Second argument must be a string' ;;
    *);;
esac

# Check if the third argument is a number
case $COUNT in
    ''|*[!0-9]*) echo 'Third argument must be a number' ;;
    *);;
esac

# Check if the fourth argument is a number
case $PERCENTAGE_THRESHOLD in
    ''|*[!0-9]*) echo 'Fourth argument must be a number' ;;
    *);;
esac

# Navigate to root directory
cd ..

# Get file location information
LOCATION=$(pwd)
FILEPATH="$LOCATION/clean_registry"

# Check if the cli file exists in the directory
if [ ! -x "$FILEPATH" ]
then
  echo 'Clean registry manager executable file not found'
  echo 'run '\''build.sh'\'' to build the executable file'
  exit
fi

# Run script
"$FILEPATH" -token "$TOKEN" -registry "$REGISTRY" -count "$COUNT" -percentage "$PERCENTAGE_THRESHOLD" -wait "$WAIT_PERIOD" -cleanup="$CLEANUP_ENABLED" ${7+"-repo=$7"}

# Remove created script file
rm -f "$FILEPATH"