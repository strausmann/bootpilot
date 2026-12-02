#!/bin/sh
# Put the IPv4 network boot entry first in the UEFI BootOrder, so the machine asks the PXE
# server again after a reboot. The installer places "ubuntu" first; without this the machine
# would never be offered a reinstall.
#
# Calibrated on Dell firmware ("Onboard NIC(IPV4)"). Not used for virtual machines or other
# firmware before the entry name has been measured for that device type.
#
# Exit status: 0 the NIC entry is now first; 1 no IPv4 network entry found; 2 efibootmgr could
# not change the order; 3 efibootmgr unusable (not an EFI boot); 4 the order did not take.
log="${PXE_FIRST_LOG:-/root/efibootmgr-after-reorder.txt}"
list=$(efibootmgr 2>/dev/null) || exit 3
n=$(printf '%s\n' "$list" | awk '/IPV4|IPv4/ {print substr($1,5,4); exit}')
[ -n "$n" ] || exit 1
rest=$(printf '%s\n' "$list" | sed -n 's/^BootOrder: //p' | tr ',' '\n' | grep -v "^$n\$" | paste -sd,)
efibootmgr -o "$n${rest:+,$rest}" >/dev/null 2>&1 || exit 2
first=$(efibootmgr | sed -n 's/^BootOrder: //p' | cut -d, -f1)
efibootmgr -v >"$log" 2>&1
[ "$first" = "$n" ] || exit 4
