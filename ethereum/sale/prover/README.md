# Program RISC Zero dla bloków QWID

Program `qwid-envelope-guest` przyjmuje dwa kolejne bloki w formacie `blocks.Block.GetBytes()`, flagę kodowania atestacji, ChainTag i klucz producenta. Wewnątrz zkVM przelicza hashe nagłówków, treści i bloków, połączenie z rodzicem, korzenie transakcji, nonce loterii, wstępny próg trudności, akumulator RANDAO oraz podpis nagłówka potomka w schemacie Falcon-padded-512 lub Falcon-padded-1024. Rejestr węzła służy eksporterowi do wybrania klucza na wysokości rodzica. Program sprawdza poprawność podpisu dla klucza z wejścia. Powiązanie tego klucza z uprawnieniami operatora wymaga sprawdzenia rejestru względem zweryfikowanego korzenia kontekstu.

Dziennik ma 327 bajtów. W kolejności zawiera ASCII `QWID/block-envelope/v1`, bajt flagi atestacji, hash rodzica i potomka, wysokość i timestamp potomka jako osiem bajtów little-endian, SC z nagłówka potomka (stan **po rodzicu**), ticket, korzeń transakcji, BLAKE2b-256 obu pełnych serializacji, ChainTag i BLAKE2b-256 klucza producenta. Hashe pełnych serializacji wiążą również pola wyłączone przez węzeł z identyfikatora bloku, w tym podpis i `BlockFee`. Program konsensusu musi osobno sprawdzić wysokość opłaty. Publiczny wynik komponentu ma odrębną domenę od 32-bajtowych zobowiązań przyjmowanych przez klienta Ethereum.

## Odtworzenie

Eksporter otwiera RocksDB w trybie odczytu. Wartość `-height` odnosi się do potomka. Podaj plik genesis tej samej sieci oraz dwa dostępne bloki, z których drugi ma podpis producenta Falcon. Do budowy potrzebne są Go z zależnościami węzła, Rust z narzędziami RISC Zero 3.1.0 i Docker dla Groth16. Z katalogu głównego repozytorium wykonaj:

```sh
go run ./ethereum/sale/prover/export -db "$DB" -genesis "$GENESIS" -height 13 -out /tmp/block.witness
cargo test --locked --manifest-path ethereum/sale/prover/header/Cargo.toml
cargo build --release --locked --manifest-path ethereum/sale/prover/host/Cargo.toml
ethereum/sale/prover/host/target/release/qwid-envelope-host /tmp/block.witness /tmp/block.receipt
cmp /tmp/block.witness.go-journal /tmp/block.receipt.journal
```

Para testowa z archiwum dwuwęzłowej próby A1 (bloki 12 i 13) oraz dziennik Go znajdują się w `header/tests/data`. Do odtworzenia samego dowodu można przekazać `block13.witness` bezpośrednio gospodarzowi. Archiwum jest próbką formatu bloków wcześniejszej sieci testowej. Do weryfikacji w lokalnym EVM służy test `testRiscZero` opisany w [instrukcji pomiarowej](../prover-bench/README.md). Ustaw `QWID_BENCH_PUBLIC` na bajty pliku `.journal`, `QWID_BENCH_SEAL` na `.seal` i `QWID_BENCH_PROGRAM` na identyfikator wypisany przez gospodarza.

## Integracja E3

Klient `QwidLightClient` uwierzytelnia kontekst od genesis. Konstruktor wymaga dowodu `QwidSale/genesis/v2` dla ChainTag i kompletnego początkowego nagłówka. `QwidSale/block/v2` wiąże oba korzenie rodzica (SC i kontekst) oraz oba korzenie potomka. `QwidSale/receipt/v2` wiąże korzenie dokładnie tej gałęzi z konkretnym oświadczeniem o dostawie. `QWID_GENESIS_CONTEXT` w procedurze wdrożenia ustala oczekiwany początkowy korzeń kontekstu. Zmiana dotyczy klienta na Ethereum.

Do potwierdzenia zamówienia pozostaje wykonywanie przejść stanu po genesis (w tym rejestru kluczy, aktywnych schematów, trudności, stakingu, transakcji i EVM), sprawdzenie rozliczenia wskazanego przelewu oraz publikowanie takich dowodów.

### Początkowy kontekst sieci

Druga ścieżka tego samego obrazu przyjmuje `G` i kanoniczny JSON genesis w formacie `genesis.GenesisConfigDigest`, z pustym polem `signature`. Program wyprowadza digest konfiguracji i ChainTag z przypiętym zestawem stałych protokołu. Z par kluczy operatora i alokacji stakingowych wyznacza adresy właścicieli, odrzuca przypisanie jednego klucza dwóm właścicielom i buduje początkowy korzeń rejestru. W tej wersji ścieżka genesis obsługuje parę Falcon-padded-512 i MAYO-2. Go tworzy niezależny wynik za pomocą `common.IdentityAddress`, `genesis.GenesisConfigDigest` i `stateDB.ReferenceRoot`.

Każdy wpis rejestru ma ścieżkę `H(0x01 || id_klucza)` i wartość `H(slot || adres_właściciela || H(klucz_publiczny))`. H oznacza BLAKE2b-256. Drzewo ma tę samą regułę promocji pojedynczego liścia co `stateDB.ReferenceRoot`, z tagami `0xa0` i `0xa1`. Kontekst początkowy to `H("QWID/context/v1" || digest_genesis || korzeń_rejestru || 32_bajty_zera)`. Ostatnie pole jest początkowo pustym drzewem pozostałego kontekstu. Dziennik `QWID/genesis-context/v1` zawiera kolejno ChainTag, digest genesis, korzeń rejestru i korzeń kontekstu. Poza zakresem tego dziennika pozostają poprawność alokacji, post-genesis SC i podpis bloku 0. Konstruktor klienta wymaga ich uwierzytelnienia w pełnym dowodzie `QwidSale/genesis/v2`.

```sh
go run ./ethereum/sale/prover/export -context -genesis "$GENESIS" -out /tmp/initial.witness
ethereum/sale/prover/host/target/release/qwid-envelope-host /tmp/initial.witness /tmp/initial.receipt
cmp /tmp/initial.witness.go-journal /tmp/initial.receipt.journal
```

### Podpisany blok genesis

Opcja `-signed-genesis` odczytuje blok 0 z archiwum węzła. Program sprawdza jego podpis Falcon względem klucza operatora z konfiguracji, adres operatora, ChainTag, datę, trudność, zobowiązanie do treści i korzeń listy transakcji. Dziennik `QWID/signed-genesis/v1` zawiera kolejno ChainTag, digest konfiguracji, korzeń rejestru, korzeń kontekstu i hash bloku. Uwierzytelnienie SC po wykonaniu alokacji wymaga osobnego sprawdzenia wykonania genesis.

```sh
go run ./ethereum/sale/prover/export -signed-genesis -db "$DB" -genesis "$GENESIS" -out /tmp/signed-genesis.witness
ethereum/sale/prover/host/target/release/qwid-envelope-host /tmp/signed-genesis.witness /tmp/signed-genesis.receipt
cmp /tmp/signed-genesis.witness.go-journal /tmp/signed-genesis.receipt.journal
```

### Wykonanie genesis sieci testowej

Tryb `-execute-genesis` obsługuje dwa podpisane genesis:

| Sieć | ChainTag | Operacje w bloku 0 |
|---|---|---|
| Referencyjna | `b9728369e4f6229e57f2b4dc268978719ae9ed08fd0837b576471d22e8205a07` | Dwie pozycje stakingowe i cztery przelewy, w tym polityki escrow i multisig |
| Działający testnet | `304ece61725f23c7e6f33d6c1901c3f4636616cc8c3fe0d8d4bda5192dfa3854` | Jedna pozycja stakingowa i jeden przelew z polityką escrow |

Program w zkVM sprawdza ChainTag konfiguracji, nagłówek i podpis operatora,
odtwarza hashe przelewów i sprawdza ich podpisy oraz kolejność. Rozlicza
staking, wypłaty, polityki odbiorców i nagrodę delegowaną. Buduje drzewo rekordów natywnych,
łączy je z pustym drzewem EVM tego bloku i wylicza początkowy kontekst
z rejestru kluczy. Dziennikiem jest 32-bajtowy digest ABI wymagany przez
konstruktor `QwidLightClient`, z zerowym biletem loterii dla bloku 0.

```sh
go run ./ethereum/sale/prover/export -execute-genesis -db "$DB" -genesis "$GENESIS" -out /tmp/exec-genesis.witness
ethereum/sale/prover/host/target/release/qwid-envelope-host /tmp/exec-genesis.witness /tmp/exec-genesis.receipt
cmp /tmp/exec-genesis.witness.go-journal /tmp/exec-genesis.receipt.journal
```

Wejście dla działającego testnetu znajduje się w `header/tests/data/live-genesis.witness`.
Można je podać bezpośrednio do programu hosta i porównać wynik z `live-genesis.journal`.

Repozytorium zawiera też pełne wejście testowe w `header/tests/data/signed-genesis.witness`.
Aby odtworzyć sam dowód bez archiwum Go, skopiuj plik i zmień pierwszy bajt
z `J` (podpis) na `K` (wykonanie). Pozostałe bajty są identyczne.

```sh
cp ethereum/sale/prover/header/tests/data/signed-genesis.witness /tmp/exec-genesis.witness
printf K | dd of=/tmp/exec-genesis.witness conv=notrunc status=none
ethereum/sale/prover/host/target/release/qwid-envelope-host /tmp/exec-genesis.witness /tmp/exec-genesis.receipt
cmp ethereum/sale/prover/header/tests/data/executed-genesis.journal /tmp/exec-genesis.receipt.journal
```

Plik `.checkpoint.json` zawiera dane nagłówka dla Ethereum. Eksporter pobiera
SC spod wysokości 0 z archiwum Go: pierwsze 32 bajty rekordu to korzeń stanu,
kolejne 32 to hash bloku 0, który eksporter porównuje z blokiem z archiwum.
Weryfikator wylicza SC z operacji genesis.
Test `go test ./genesis -run '^TestProverGenesisExecution$'` uruchamia węzeł
na pustej bazie z tym samym podpisem i porównuje wynik. Inny genesis wymaga
obrazu obsługującego jego konfigurację i rodzaje alokacji. Weryfikacja kolejnych
bloków i dostawy wymaga dalszej implementacji przed wdrożeniem klienta kampanii.

### Paczki i reorganizacje

`export -count N -height H` eksportuje bloki od `H-N+1` do `H`. Odrębny obraz `qwid-batch-guest` przyjmuje od 1 do 32 elementów. Dla każdej pary sprawdza te same reguły co program pojedynczego bloku. Sprawdza dodatkowo kolejność wysokości, ChainTag, sposób kodowania atestacji, hash rodzica i identyczność pełnego bloku na styku sąsiednich elementów. Jeden Groth16 uwierzytelnia dzienniki wszystkich elementów. Wersja oblicza je kolejno w gościu. Ograniczenie wejścia gospodarza wynosi 64 MiB na paczkę. Eksporter umożliwia użycie mniejszej paczki.

```sh
go run ./ethereum/sale/prover/export -db "$DB" -genesis "$GENESIS" -height 13 -count 2 -out /tmp/blocks.witness
ethereum/sale/prover/host/target/release/qwid-envelope-host /tmp/blocks.witness /tmp/blocks.receipt
cmp /tmp/blocks.witness.go-journal /tmp/blocks.receipt.journal
```

W kliencie Ethereum `submitBatch(parent, headers, proof)` weryfikuje pełny dziennik `QwidSale/batch/v1`, obejmujący tag i genesis sieci, hash, SC, kontekst i wysokość rodzica oraz `keccak256(abi.encode(headers))`. Po jednej weryfikacji zapisuje wszystkie pośrednie kotwice. Dane już zapisane na danej wysokości i gałęzi muszą być identyczne. Paczka z błędnym elementem jest odrzucana w całości. Wybór gałęzi, głębokość potwierdzeń i okres oczekiwania pozostają sprawdzane dla poszczególnych kotwic. Skrypt publikacji przyjmuje `BATCH_UPDATE` zakodowane jako `(bytes32,Header[],bytes)` w funkcji `Relay.batch()`.

Test lokalny dla 32 nowych kotwic na wysokościach 1–32 zużył 7 533 082 gazu na wywołanie z testowym weryfikatorem. Pomiar obejmuje zapis indeksów przodków i zależy od wysokości. Limit 32 jest parametrem tej implementacji transportu. Program paczki nagłówków emituje dziennik `QWID/block-envelope-batch/v1`; do rozliczenia kampanii potrzebna jest paczka zweryfikowanych **pełnych** przejść stanu.

### Zweryfikowane artefakty

| Wejście | Dziennik | Groth16 dla EVM | Czas pojedynczej próby CPU |
|---|---:|---:|---:|
| Kontekst genesis | 151 B | 260 B | 1375,99 s |
| Podpisany blok 13 archiwum A1 | 327 B | 260 B | 516,94 s |
| Paczka bloków 12 i 13 archiwum A1 | 683 B | 260 B | 537,44 s |

Próby częściowo nakładały się na tej samej maszynie. Czasy obejmują całe wywołanie gospodarza i nie są pomiarem przepustowości działającego mostu. Wszystkie trzy dzienniki były identyczne bajt po bajcie z wynikiem Go. Weryfikator Solidity RISC Zero 3.1.0 przyjął każdy dowód oraz odrzucił zmianę jednego bitu w odpowiadającym dzienniku. Samo wywołanie weryfikatora w lokalnym EVM kosztowało po 231 257 gazu. Rejestr `proofs/vectors.json` wiąże artefakty z identyfikatorami obu obrazów RISC Zero. Po przygotowaniu weryfikatorów w `prover-bench/evm/lib` zgodnie z instrukcją pomiarową można uruchomić testy wektorów poleceniem `python3 ethereum/sale/prover/proofs/check.py`, mając `forge` w `PATH`.

Dla pełnego wykonania podpisanego genesis sieci testowej powstał także
260-bajtowy dowód Groth16 dla obrazu
`0x19276638f786d98764928f6433baabc62023c44a4b1a4a88cae5b70cb3336c87`.
Generowanie na maszynie referencyjnej trwało około 21 minut. Konstruktor
`QwidLightClient` przyjął go za pośrednictwem `QwidValidityVerifier` i weryfikatora
RISC Zero. Ten sam dowód przy zmianie jednego bitu SC spowodował odrzucenie wdrożenia.
Skrypt `proofs/check.py` powtarza obie próby z zapisanym dowodem i danymi nagłówka.
