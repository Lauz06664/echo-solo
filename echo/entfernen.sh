#!/system/bin/sh
# Laeuft auf dem Echo, aufgerufen von entfernen.ps1: nimmt echo-solo samt Schluessel wieder weg.
D=$ROOT/data/local/echo-solo
C=$ROOT/data/local/hassmic/hassmic.conf
if grep -q '# echo-solo$' $C; then
    sed '/# echo-solo$/d' $C > $C.neu && sh -n $C.neu && chmod 644 $C.neu && mv -f $C.neu $C || { rm -f $C.neu; echo "FEHLER: hassmic.conf nicht geaendert"; exit 1; }
fi
rm -rf $D
sync
echo FERTIG
