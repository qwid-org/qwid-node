# A1 – próba dwóch węzłów, 9 grudnia 2026

**Wynik pozytywny.** Dwa procesy `cmd/mining`, osobne bazy RocksDB i osobne przestrzenie sieciowe. Oba węzły uruchomiono z tej samej kompilacji lokalnego `dev` na `a964e7e` z poprawką A1 z drzewa roboczego. SHA-256 binarnego pliku węzła: `60b233ba2510c68222f327257593300bbe4739200f2fb68158c5d27728bd20b1`.

W prywatnym genesis odbiorca miał 20 000 QWD. Na wysokości 12 łańcuch przyjął przelew escrow na 1,2 QWD i zlecenie multisig na 2,3 QWD. Zatwierdzenie multisig weszło do bloku 13. Escrow rozliczyło się w bloku 20. Na wysokości 22 oba węzły zwróciły przez RPC ten sam blok.

Zatrzymano B. Na jego bazie narzędzie zbudowane z tego samego kodu wywołało produkcyjne `services.ResetAccountsAndBlocksSync(12)`. Następnie dla obu wpisów wywołało kontrolę duplikatu używaną przez walidator. Przy każdym pomiarze sprawdzono obecność wpisu osobno w pamięci i w RocksDB, a zapisany SC porównano z korzeniem wyliczonym ze stanu. Po ponownym uruchomieniu B zsynchronizował bloki z A przez P2P. A kontynuował produkcję bez cofania.

| Pomiar | Wysokość | Saldo odbiorcy w jednostkach bazowych | Oba wpisy oczekują | Korzeń SC |
|---|---:|---:|---|---|
| B przed cofnięciem | 22 | 2000350000000 | nie | `8e5dda3736f4bba60c7e4815fa362485c1a4cec338710a365efb86a482b6743c` |
| B po cofnięciu | 12 | 2000000000000 | tak | `610efd01834dc5c606fa0cea144d518a7a7fe36c781dfe8d1923def75340d8c2` |
| B po sprawdzeniu obu wpisów w indeksie | 12 | 2000000000000 | tak | `610efd01834dc5c606fa0cea144d518a7a7fe36c781dfe8d1923def75340d8c2` |
| A po zakończeniu produkcji | 24 | 2000350000000 | nie | `193ce1a1fa9d9614fd5b7bf37206692e8857b0834266801547113d9497e39569` |
| B po restarcie i synchronizacji | 24 | 2000350000000 | nie | `193ce1a1fa9d9614fd5b7bf37206692e8857b0834266801547113d9497e39569` |

Końcowy hash bloku na obu węzłach: `20e79146412d843253bf550a675d10cd0ddb213de48e21a5989a064dac60ecdc`. Łączny przyrost salda wyniósł dokładnie 3,5 QWD.

Zakres próby obejmował wymuszone cofnięcie, odtworzenie kolejek, bezpośrednią kontrolę obu znaczników włączenia oraz synchronizację tego samego łańcucha po P2P. Automatyczny wybór konkurencyjnej gałęzi i obsługa przez P2P całego nieważnego bloku pozostają poza tym pomiarem.
