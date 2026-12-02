#!/bin/sh
# Read-only diagnostics for the reference FreshTomato/Entware installation.
# No print jobs, configuration writes or service restarts.
set -u
QUEUE=Brother_HL_L2300D
FAILED=0

date
uptime
if grep -q ' /opt ' /proc/mounts && [ -x /opt/bin/lpstat ]; then
    echo 'OK: /opt is mounted and lpstat is available'
else
    echo 'ERROR: Entware /opt is unavailable'
    FAILED=1
fi
for service in cupsd airprint-bridge avahi-daemon dbus-daemon p9100d; do
    if pidof "$service" >/dev/null 2>&1; then
        echo "OK: $service process exists"
    else
        echo "ERROR: $service process absent"
        FAILED=1
    fi
done
if [ -x /opt/bin/lpstat ]; then
    if /opt/bin/lpstat -p "$QUEUE"; then
        /opt/bin/lpstat -a "$QUEUE"
    else
        echo 'ERROR: expected CUPS queue is unavailable even if cupsd is running'
        FAILED=1
    fi
fi
if [ -r /opt/etc/cups/printers.conf ] && \
        grep -q '<Printer Brother_HL_L2300D>' /opt/etc/cups/printers.conf; then
    echo 'OK: reference queue configuration is readable'
else
    echo 'ERROR: reference printers.conf is missing, unreadable or has no expected queue'
    FAILED=1
fi
if [ -e /dev/usb/lp0 ]; then
    echo 'INFO: printer device node exists; stale device nodes do not prove USB health'
else
    echo 'ERROR: printer device node absent'
    FAILED=1
fi
if [ -r /proc/bus/usb/devices ]; then
    grep -E 'Product=|Manufacturer=|Vendor=' /proc/bus/usb/devices
fi
echo 'Recent kernel messages (review before sharing):'
dmesg | tail -n 30
exit "$FAILED"
