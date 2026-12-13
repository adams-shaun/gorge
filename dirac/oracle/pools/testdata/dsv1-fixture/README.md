# dsv1-fixture

A stand-in for `$POD_DECKS_ROOT`, the deck sample's private bracket tree, laid out the same way:
`<bracket>/decks/*.json` (gorge deck JSON, format commander, 100 cards) and `<bracket>/targets.txt`
(the bracket's lowered cards that have no lockstep evidence yet). The decks are copies of the
repository's own hosted decks (`testkit/testutil/decks`, each `name` set to its file stem), so
nothing here comes from the private sample. They are picked so that each bracket keeps at least
four decks after `--max-refused 3 --four-seat` and its pods are not all refused as an interaction
pair.

The runner over this fixture, from the worktree root (about a minute under 4 GB):

    F=dirac/oracle/pools/testdata/dsv1-fixture R=/tmp/podroot
    for b in precon casual cedh; do
      B=$(echo $b | tr a-z A-Z)
      python3 dirac/oracle/pools/decks.py --set DSV1-$B --from-decks $F/$b/decks \
        --emit-cards dirac/cardset/pools/dsv1-$b/cards.txt
    done
    make dirac-tables
    for b in precon casual cedh; do
      B=$(echo $b | tr a-z A-Z)
      python3 dirac/oracle/pools/decks.py --set DSV1-$B --from-decks $F/$b/decks --deck-size 100 \
        --max-refused 3 --allow-unverified --four-seat --label decksample $R/dsv1-$b
    done
    systemd-run --user --scope -q -p MemoryMax=4G env GOMEMLIMIT=3GiB POD_POOL_ROOT=$R \
      POOLS="pod-dsv1-precon pod-dsv1-casual pod-dsv1-cedh" POD_POLICY=heuristic CMD_MINI=0 PODS=24 \
      bash scripts/dirac-evidence.sh /tmp/dsv1-out

The real pass runs the same commands with `F=$POD_DECKS_ROOT` and `PODS=400` under `MemoryMax=16G`
and `GOMEMLIMIT=12GiB`. It rewrites the three `cards.txt` lists (and `make dirac-tables` rewrites
their `ids.tsv`) from the sample's decks, then
`python3 scripts/dirac-first-refusals.py evidence <out> --pools "pod-dsv1-precon pod-dsv1-casual pod-dsv1-cedh"`
writes the evidence lists.
