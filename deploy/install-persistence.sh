#!/bin/sh

# Run on the router only after a healthy replacement ENTWARE filesystem is
# mounted and /opt points to its Entware tree.

set -u
set -e

USB_ROOT="${1:-/tmp/mnt/ENTWARE}"
HERE=`dirname "$0"`
STAMP=`date +%Y%m%d-%H%M%S`

case "$USB_ROOT" in
    /tmp/mnt/*) ;;
    *) echo "Refusing unsafe USB mount point: $USB_ROOT" >&2; exit 1 ;;
esac

if [ ! -x /opt/etc/init.d/rc.unslung ]; then
    echo "Entware is not available at /opt" >&2
    exit 1
fi
if [ ! -d "$USB_ROOT/opt" ]; then
    echo "Expected Entware tree is absent: $USB_ROOT/opt" >&2
    exit 1
fi
if [ ! -f "$HERE/00-entware-airprint.autorun" ] || \
   [ ! -f "$HERE/airprint-healthcheck" ]; then
    echo "Run this script from the deploy directory" >&2
    exit 1
fi

mkdir -p /opt/sbin

if [ -e "$USB_ROOT/00-entware-airprint.autorun" ]; then
    cp -p "$USB_ROOT/00-entware-airprint.autorun" \
        "$USB_ROOT/00-entware-airprint.autorun.bak-$STAMP"
fi
if [ -e /opt/sbin/airprint-healthcheck ]; then
    cp -p /opt/sbin/airprint-healthcheck \
        "/opt/sbin/airprint-healthcheck.bak-$STAMP"
fi

cp "$HERE/00-entware-airprint.autorun" \
    "$USB_ROOT/00-entware-airprint.autorun"
cp "$HERE/airprint-healthcheck" /opt/sbin/airprint-healthcheck
chmod 755 "$USB_ROOT/00-entware-airprint.autorun" \
    /opt/sbin/airprint-healthcheck

# Install the RAM copy and cron entry now; the autorun repeats this at boot.
cp /opt/sbin/airprint-healthcheck /tmp/airprint-healthcheck
chmod 755 /tmp/airprint-healthcheck
cru d AirPrintWatchdog >/dev/null 2>&1
cru a AirPrintWatchdog "*/2 * * * * /tmp/airprint-healthcheck"
/tmp/airprint-healthcheck

echo "Persistence installed. Backup suffix: $STAMP"
echo "Verify the queue, IPP response and Bonjour as described in docs/INSTALL.md before rebooting."
