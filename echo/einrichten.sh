#!/system/bin/sh
# Laeuft auf dem Echo, aufgerufen von installieren.ps1. Die neuen Dateien liegen in $D/neu.
D=$ROOT/data/local/echo-solo
C=$ROOT/data/local/hassmic/hassmic.conf
LINE='if [ "$1" = satellite ]; then sh /data/local/echo-solo/start.sh < /dev/null > /dev/null 2>&1 & fi # echo-solo'
fail() { echo "FEHLER: $*"; rm -rf $D/neu; exit 1; }
[ -f $C ] || fail "echo-dot-assist ist auf diesem Echo nicht eingerichtet"
[ -x $ROOT/system/hassmic/runas ] || fail "/system/hassmic/runas fehlt"
for f in echo-solo start.sh config; do [ -s $D/neu/$f ] || fail "$f kam nicht an"; done
chown root:root $D $D/neu/echo-solo $D/neu/start.sh && chmod 755 $D $D/neu/echo-solo $D/neu/start.sh || fail "Rechte"
chown puffin:puffin $D/neu/config && chmod 600 $D/neu/config || fail "Rechte der Einstellungen"
for f in echo-solo start.sh config; do mv -f $D/neu/$f $D/$f || fail "$f nicht abgelegt"; done
rm -rf $D/neu
# Ordner der Einstellungsseite.  Was dort geaendert wurde, gilt nach einer Installation nicht mehr: einstellungen.txt zaehlt
mkdir -p $D/seite && rm -f $D/seite/einstellungen.json && chown puffin:puffin $D/seite && chmod 700 $D/seite || fail "Ordner der Einstellungsseite"
if ! grep -q '# echo-solo$' $C; then
    cp $C $D/hassmic.conf.vorher || fail "keine Sicherung von hassmic.conf"
    { cat $C; echo; echo "$LINE"; } > $C.neu && sh -n $C.neu && chmod 644 $C.neu && mv -f $C.neu $C || { rm -f $C.neu; fail "hassmic.conf nicht geaendert"; }
fi
sync
echo FERTIG
