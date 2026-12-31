#!/system/bin/sh
# Haelt echo-solo am Laufen. Gestartet von der Zeile "echo-solo" in /data/local/hassmic/hassmic.conf.
D=/data/local/echo-solo
[ -z "$(pidof echo-solo)" ] || exit 0
echo 800 > /proc/self/oom_score_adj     # wird der Speicher knapp, geht dies zuerst, nicht hassmic
export GOMEMLIMIT=48MiB
while :; do
    [ "$(wc -c < $D/log 2>/dev/null || echo 0)" -lt 262144 ] || mv -f $D/log $D/log.1
    # Gruppe 3990: nur damit laesst die Firewall von echo-dot-assist (lockdown.sh) ein Programm ins Internet
    /system/hassmic/runas puffin 3990,inet $D/echo-solo -config $D/config -seite :28790 -gespeichert $D/seite/einstellungen.json >> $D/log 2>&1
    echo "beendet ($?), neuer Start in 5 s" >> $D/log
    sleep 5
done
