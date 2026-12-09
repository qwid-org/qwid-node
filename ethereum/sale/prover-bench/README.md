# Porównanie lokalnych generatorów dowodów QWID

Oba programy wykonują tę samą funkcję Rust z katalogu `lottery`. Dla 128 kont delegowanych koduje ona wejście do loterii QWID, liczy BLAKE2b-256 i porównuje 128-bitową wartość losowania. W razie remisu pomiar wybiera mniejszy identyfikator. Dane są stałe, aby wynik można było odtworzyć. Publiczny wynik ma 34 bajty i zawiera identyfikator oraz pełny zwycięski hash. Test `TestProverLotteryVector` odtwarza go z produkcyjnych funkcji węzła Go. Oba programy gospodarza sprawdzają uwierzytelniony przez dowód wynik z plikiem `expected.bin`.

## Odtworzenie pomiaru

Wykorzystane narzędzia to RISC Zero 3.1.0, jego kompilator Rust 1.97.0 oraz SDK i kompilator SP1 z wydania v6.10.0. Na Linuksie potrzebny jest również Protobuf z plikami nagłówkowymi. W pomiarze użyto protoc 31.1. Pakiety Cargo mają przypięte pliki blokady. Polecenia startują z katalogu `ethereum/sale/prover-bench`.

```sh
cargo build --manifest-path risc0-host/Cargo.toml --release --locked
(cd sp1-guest && cargo prove build --output-directory /tmp --elf-name qwid-sp1.elf)
cargo build --manifest-path sp1-host/Cargo.toml --release --locked

export RAYON_NUM_THREADS=12
export RISC0_SERVER_PATH="$(command -v r0vm)"
taskset -c 0-11 risc0-host/target/release/qwid-risc0-host /tmp/qwid-r0.receipt
taskset -c 0-11 sp1-host/target/release/qwid-sp1-host /tmp/qwid-sp1.elf /tmp/qwid-sp1.proof
```

Weryfikacja obejmuje natywne dowody CPU, odpowiednio composite i core. Czas generowania obejmuje wywołanie lokalnego generatora. Czas weryfikacji obejmuje lokalną weryfikację kryptograficzną. Rozmiar jest rozmiarem serializowanego dowodu z publicznym wynikiem. Każdy gospodarz kończy się błędem przy rozbieżności tego wyniku. Te programy służą wyłącznie do pomiaru. Dowód dostawy wymaga wykonania konsensusu od zatwierdzonego rodzica, sprawdzenia podpisów i rozliczenia konkretnego przelewu oraz weryfikacji na Ethereum.

## Wyniki na maszynie referencyjnej

Ryzen 9 7900X, 12 wątków Rayon, przypisanie CPU 0–11. Wykonano trzy pary prób, uruchamiając generatory kolejno. W tabeli podano mediany czasów. Inne zadania systemu mogły zajmować CPU. Rozmiary obejmują serializację SDK.

| System i tryb | Cykle gościa | Generowanie | Weryfikacja CPU | Bajty | Szczyt RSS procesu (GiB) |
|---|---:|---:|---:|---:|---:|
| RISC Zero composite | 1 049 281 | 108,224 s | 25,37 ms | 525 736 | 9,18 |
| SP1 core | 437 542 | 18,839 s | 73,24 ms | 2 783 009 | 10,28–10,37 |

Każda z sześciu prób odtworzyła 34-bajtowy wynik węzła i zweryfikowała dowód. Cykle odnoszą się do programu skompilowanego dla danej maszyny wirtualnej. Pomiar ogranicza się do losowania i nie wyznacza czasu potwierdzenia zamówienia.

## Próba Groth16 w lokalnym EVM

Oba programy gospodarza przyjmują dodatkowy argument `groth16` na końcu polecenia. W tym trybie SDK korzystają z parametrów swoich obwodów i z Dockera. Po wygenerowaniu pokwitowania RISC Zero uruchom `cargo run --manifest-path risc0-host/Cargo.toml --release --locked --example export -- /tmp/qwid-r0.receipt`. Eksporter RISC Zero i gospodarz SP1 zapisują plik `<ścieżka-dowodu>.seal` i wypisują `program=0x…`.

Test `evm/test/Verify.t.sol` uruchamia weryfikator Solidity dla poprawnego wyniku i sprawdza odrzucenie wyniku ze zmienionym bitem. W `evm/lib` umieść odsyłacze `risc0` do `contracts/src` wydania `v3.1.0`, `sp1` do `contracts/src` rewizji `d3629729c3216eb51bd4859d027a8eb729399fa4` i `openzeppelin` do `ethereum/sale/lib/openzeppelin-contracts`. Ustaw `QWID_BENCH_PROGRAM` na identyfikator z gospodarza, `QWID_BENCH_SEAL` i `QWID_BENCH_PUBLIC` na bajty pliku `.seal` i `expected.bin` zapisane szesnastkowo z prefiksem `0x`. Następnie uruchom `forge test --root evm --offline --use /usr/bin/solc --match-test testRiscZero -vv` lub `--match-test testSP1`. Pomiar `verify gas` obejmuje samo wywołanie wdrożonego w teście weryfikatora. [Weryfikator RISC Zero](https://github.com/risc0/risc0-ethereum/tree/v3.1.0/contracts/src/groth16) · [Weryfikator SP1](https://github.com/succinctlabs/sp1-contracts/tree/d3629729c3216eb51bd4859d027a8eb729399fa4/contracts/src/v6.1.0)

| Groth16, jedna próba na system | Generowanie | Weryfikacja SDK | Zapis SDK | Bajty dowodu przekazywane weryfikatorowi | Gaz wywołania weryfikatora |
|---|---:|---:|---:|---:|---:|
| RISC Zero 3.1.0 | 179,098 s | 2,885 ms | 565 B | 260 B | 231 257 |
| SP1 6.10.0, obwód v6.1.0 | 281,336 s | 227,112 ms | 1727 B | 356 B | 223 376 |

Oba oficjalne weryfikatory przyjęły rzeczywisty dowód i odrzuciły zmieniony wynik. Warunki tej próby obejmowały lokalną instalację parametrów i pierwsze użycie obrazów. Czasy generowania są pojedynczymi obserwacjami. Przypisanie rdzeni i limit Rayon dotyczą procesów gospodarza. Gaz zmierzono przy solc 0.8.24 i optymalizatorze ustawionym na 200 przebiegów, bez kosztu transakcji Ethereum i kontraktów sprzedaży. Dla tej próbki RISC Zero skrócił generowanie Groth16 o około 102 s, a SP1 obniżył koszt weryfikacji o 7881 gazu. Pełne przejście stanu wymaga osobnego pomiaru na reprezentatywnych blokach.
