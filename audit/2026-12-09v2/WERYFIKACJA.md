# Weryfikacja zaleceń audytu v2 na dev

Audyt wskazuje `731543a` na main. Lokalne `b7c72ab` na dev ma to samo drzewo Git, `75e7edeafc11d857795daaa071efa14b5a1d3c5e`. Poniższe zmiany dotyczą źródeł. W działającej sieci pozostaje dotychczasowy podpisany genesis i dotychczasowe reguły walidacji.

| Ustalenie | Wynik weryfikacji i zakres zmiany |
|---|---|
| R4-POOL-01 | Pula i producent używają tych samych minimów kwoty i reszty co walidator. Jeden nadawca może zająć jedno miejsce dla własnej operacji na pozycji. Po odrzuceniu konkretnych transakcji producent ponawia selekcję w ograniczonym czasie. |
| R4-KEYS-01, 03 | Odebranie ochrony cenowej zachowuje ujawnienie w zwykłej puli. Starsze powiązanie ma pierwszeństwo, a jego wysokość pozostaje w ograniczonej pamięci również po usunięciu transakcji. Po bloku węzeł sprawdza także pokrycie opłaty. Web UI pozwala jawnie podnieść cenę śledzonego ujawnienia. To polityka węzła. Sieć nadal nie gwarantuje właścicielowi włączenia transakcji do bloku. |
| R4-KEYS-02 | Podpis partnera dotyczy otwarcia. Po otwarciu konta kolejna taka transakcja jest usuwana przy sprawdzaniu puli. |
| R4-CONSENSUS-01, 02, 04 | Producent dobiera atestacje do schematów kandydata i przed rozgłoszeniem uwierzytelnia atestacje i dowody. Na żywo sprawdza producenta przed pełną walidacją podstawową. Synchronizacja ocenia producentów kolejnych bloków dopiero na stanie ich rzeczywistych rodziców. Propozycja zmiany nazw schematów w regułach walidatorów należy do przyszłego resetu. |
| R4-STATE-02, 03 | Odbudowa LTKN wymaga dostępności blokady bloku. Utrwalenie identycznego widoku tokenów zachowuje cache. Publiczny formularz DEX pobiera strony po 128 tokenów i stosuje limit żądań. Starsi klienci mogą nadal pobierać pełną listę. Zrzuty przy rozbieżności korzenia mają limit czasu wspólny dla różnych wysokości. |
| R4-NETWORK-01..04 | Pula fallback rezerwuje 16 MiB dla wybranych źródeł, przy limicie 16 MiB na źródło i 128 MiB łącznie. Zweryfikowany ciąg bloków ma osobny przydział. Sam nagłówek h+1 wspólny dla wszystkich dostawców fallback nie dowodzi pierwszeństwa danego dostawcy. Wyjątek dotyczący schematu wymaga zaobserwowanej zmiany w zweryfikowanym ciągu. Rezerwę wysyłania przyznaje zakończony zapis ramki co najmniej 1 MiB w wymaganym tempie. Oczekiwania na brakujące transakcje równoległych kandydatów trwają osobno, do ośmiu kandydatów i dwóch na źródło na danej wysokości. |
| R4-RPC-01, 02 | Jedno połączenie obsługuje maksymalnie cztery równoległe żądania. Dane żądania mają limit 1 MiB, odczyt po pierwszym bajcie i zapis odpowiedzi mają termin 30 s. |
| R4-SWEEP-01, 02 | Przy 16 MiB logger zachowuje trzy poprzednie segmenty dziennika. Uaktualniono dokumentację m.in. dla parametrów saleBota, kontroli wersji liboqs, limitu dziennika i czasu pełnego bloku. Nie odtworzono osobno wszystkich historycznych pomiarów sprzętowych. |
| R4-BRIDGE-03, 04 | Czas ciągłej przynależności do wybranej gałęzi liczony jest dla konkretnej kotwicy. Zmiana gałęzi poniżej kotwicy rozpoczyna jej nowy okres. Maksymalna głębokość cofnięcia wynosi 128. SaleBot sprawdza budżet czasu obu łańcuchów i wykonuje symulację potwierdzenia przez niezależny RPC przed wysłaniem transakcji. |
| R3-WEB-03 | Zwrot już zwalniał limit sprzedaży mimo odrzucenia płatności przez odbiorcę. Podpisywany przez WWW voucher już ma godzinny termin. Dodano wymagany limit płatnika dla kampanii płatnej, ustalany przez operatora przy wdrożeniu. Limit dotyczy adresu Ethereum. |
| R4-BRIDGE-01, 02, 05 | Otwarte przed płatną kampanią. Komponenty dowodu i dowód wykonania genesis nie potwierdzają wszystkich przejść konsensusu ani dostawy. Skrypt płatnej kampanii wymaga zatwierdzonego zestawu artefaktów w kodzie i odmawia wdrożenia przy obecnym braku zatwierdzenia. Przed odblokowaniem trzeba uzupełnić programy, niezależnie zweryfikować obrazy i statyczny weryfikator oraz zmierzyć czas dowodzenia i przekazania. |
| R4-BRIDGE-06 | Optymalizacja kosztu przyszłego mostu. Niedawny punkt startowy wymaga uwierzytelnionego powiązania z genesis. Obecny klient nadal zaczyna od genesis. |
| R4-STATE-01, R4-CONSENSUS-03, 05 | Do odrębnej decyzji dla kolejnego genesis. Dotyczy reprezentacji 64 blokad, górnej granicy długości podpisu zapasowego, minimalnej stawki atestera i uprawnień operatora przy spadku jego własnej stawki. |
| R4-SWEEP-03 | Decyzja o publikacji dokumentacji audytowej należy do właściciela repozytorium. |

Weryfikacja opiera się na porównaniu źródeł i testach repozytorium. Do przekazanego katalogu nie dołączono zestawów `lanes/` opisanych w raporcie. Testy kontraktów posługują się lokalnym EVM. Podpisanie genesis, restart sieci i transakcje w publicznej sieci nie były częścią tego sprawdzenia.

## Wyniki sprawdzenia

- `go test ./...` zakończył się kodem 0 przy dostępie do lokalnych gniazd testowych.
- Wybrane testy RPC, puli ujawnień i rotacji dziennika przeszły z `go test -race`.
- Foundry z solc 0.8.24 skompilował kontrakty i skrypty. Sześć zestawów dało 91 zaliczonych testów.
- Lokalna symulacja `Deploy.s.sol:Deploy` zakończyła się oczekiwaną odmową przed nadawaniem transakcji.

## Zmiany do prób następnego genesis

Pole `consensus_rules` o wartości `v2` wybiera osobny digest. Przy włączonych atestacjach genesis wymaga minimum 1000 QWD. Producent, walidator i ocena gałęzi używają nazw schematów rodzica do atestacji. Limit dla pary podpisów wynika z budżetu 4 MiB dla 255 dowodów. Po zmianie stakingu konto o łącznej stawce walidatora traci operatora poniżej wymaganego własnego wkładu. Udziały i wypłaty delegujących pozostają w pozycji. Profil wymaga osobnego podpisania przy resecie.

Klient Ethereum wybiera osobny identyfikator obrazu dla każdego rodzaju dowodu. Zapisuje rodzica i najwyżej jeden dodatkowy odsyłacz do przodka na blok. Skrypt płatnej kampanii nadal wymaga zatwierdzonego zestawu obrazów. Pozostają pełne wykonanie konsensusu i dostawy w proverze, pomiary, format osobnych rekordów blokad oraz reguła konsensusu dla pierwszeństwa odzyskiwania. Powyższe wyniki pełnych zestawów dotyczą wcześniejszego stanu kodu.
