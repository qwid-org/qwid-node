# Proponowane poprawki

## B1. Ograniczenie pauz produkcji podczas szukania wspólnego przodka

- **Czas pauzy.** Ograniczyć cały spacer do 3 minut pauzy od jej rozpoczęcia. Kolejne partie nagłówków tego samego spaceru nie przesuwają terminu.
- **Cooldown dla źródła.** Zapamiętać peera i spacer, który uruchomił pauzę. Gdy pauza kończy się bez cofnięcia łańcucha, przez 10 minut od jej zakończenia ten peer nie może ponownie wstrzymać lokalnej produkcji. Dotyczy to także wcześniejszego zakończenia spaceru. Inny peer może uzyskać pauzę, jeśli węzeł ma jeszcze dostępny czas w limicie globalnym. Odpowiedź dotycząca innego spaceru nie może zakończyć cudzej pauzy. Po udanym cofnięciu produkcją zarządza istniejący mechanizm dla przyjętego forka.
- **Limit globalny.** Sumować rzeczywisty czas pauz na szukanie przodka ze wszystkich źródeł w ruchomym oknie. Proponowany limit to 10 minut na każde 30 minut. Jeśli pozostała tylko minuta, nowa pauza może trwać najwyżej minutę. Zapobiega to ciągłemu wstrzymywaniu produkcji przez zmieniające się źródła.
- **Trust.** Odjąć źródłu jeden punkt tylko raz za niedokończone żądanie przypisane temu peerowi. Sam brak cofnięcia wystarcza do cooldownu. Jeśli peer odpowiedział prawidłowo, a lokalny węzeł dogonił gałąź lub uznał ją za słabszą, zachować jego trust. Przy implementacji uwzględnić, że obecne `ReduceTrustRegisterPeer` zapisuje też naruszenie zaliczane do progu bana.
- **Synchronizacja.** Cooldown i limit globalny dotyczą wyłącznie wstrzymania produkcji własnych bloków i wysyłania własnych nonce. Węzeł nadal może pytać dowolnego peera o nagłówki, weryfikować gałąź i po spełnieniu dotychczasowych warunków przejść na silniejszy fork.

## B3. Odzyskiwanie połączeń wychodzących mimo aktywnych połączeń przychodzących

Obecnie jedno aktywne połączenie na kanale synchronizacji może wyłączyć ponawianie połączeń z peerami z wiersza poleceń. Osobny próg w obsłudze wiadomości `hi` zatrzymuje odkrywanie peerów po osiągnięciu `MaxPeersConnected`. Oba warunki uwzględniają połączenia przychodzące. Po trzech nieudanych próbach pojedyncze wywołanie funkcji łączącej kończy pracę.

- **Odzyskiwanie peerów operatora.** Utrzymywać połączenia wychodzące do adresów z wiersza poleceń i `WHITELIST_IP`. Dla każdego adresu i kanału (sync, nonce, transakcje) sprawdzać, czy działa odpowiednie połączenie wychodzące. Brakujące łącze ponawiać niezależnie od liczby pozostałych peerów, także po zakończeniu serii trzech prób. Zachować limity częstotliwości i najwyżej jedną trwającą próbę na adres i kanał.
- **Próg odkrywania.** Przy ocenie, czy węzeł ma wystarczającą łączność z partnerami operatora, liczyć odrębne skonfigurowane adresy z aktywnym wychodzącym połączeniem sync. Rejestrować kierunek rzeczywistego połączenia. Sam wpis na liście operatora ani przychodzące połączenie z tego adresu nie potwierdzają działającego łącza wychodzącego. Zachować osobny limit połączeń wychodzących do adresów poznanych z sieci, również gdy operator skonfigurował mniej adresów niż wynosi próg odkrywania.
- **Kryterium odbioru.** Przy aktywnych połączeniach przychodzących i jednym działającym peerze operatora drugi skonfigurowany peer wraca po przerwie dłuższej niż seria prób. Węzeł sam odzyskuje jego brakujące kanały. Sprawdzić również, że same połączenia przychodzące nie wyłączają odkrywania partnerów.

## B4. Ograniczenie pamięci odbioru i liczby połączeń wychodzących

Połączenie zainicjowane przez węzeł również odbiera dane od zdalnego peera. Pętla wychodząca w `tcpip/listenerTcpService.go` składa ramki przez `frameAssembler.push`, ale nie stosuje terminu ukończenia ramki ani rozliczania pamięci używanych w odbiorze przychodzącym w `tcpip/peerHandle.go`. Dodatkowo powiadomienie o nowym peerze z `LookUpForNewPeersToConnect` uruchamia w `cmd/mining/main.go` próbę połączenia zwrotnego na danym kanale.

- **Odbiór ramek.** Stosować w obu kierunkach ten sam termin liczony od pierwszego bajtu ramki. Kolejne fragmenty nie przesuwają początku terminu. Wliczać bufory obu kierunków do jednego budżetu niedokończonych ramek na kanał. Zwalniać obciążenie po ukończeniu ramki, błędzie, zamknięciu i wymianie połączenia. Zachować obsługę bezczynnego łącza oraz czas przewidziany na prawidłowy transfer dużej ramki.
- **Limit połączeń.** Rezerwować miejsce przed rozpoczęciem próby wychodzącej. Jeden limit węzła powinien obejmować próby w toku i aktywne połączenia ze wszystkich ścieżek, także odkrywania, bootstrapu i ponownego łączenia. Rozliczać każde gniazdo TCP osobno, ponieważ jeden peer może mieć kilka kanałów. Limit dobrać do docelowej liczby peerów i kanałów. Zachować miejsce na odzyskanie połączeń operatora opisanych w B3.
- **Oddzwanianie.** Przyjęcie połączenia przychodzącego nie powinno samo uruchamiać połączenia zwrotnego. Zestawiać brakujący kanał wychodzący, gdy peer jest skonfigurowany przez operatora albo został wybrany przez mechanizm odkrywania i mieści się w limicie.
- **Kryterium odbioru.** Sprawdzić wygaśnięcie nieukończonej ramki w obu kierunkach, łączne rozliczenie pamięci na tym samym kanale oraz zwolnienie zasobów po ponownym połączeniu. Przy równoczesnych żądaniach z kilku ścieżek liczba rezerwacji i aktywnych gniazd musi pozostać w limicie, a skonfigurowany peer musi móc odzyskać swój kanał.

## B5. Kworum ważnych kluczy zapasowych przy pauzie schematu podstawowego

**Proponowana reguła konsensusu.** Blok wprowadzający pauzę schematu podstawowego musi spełniać dodatkowy warunek. Po wejściu pauzy operatorzy reprezentujący co najmniej 2/3 całej uprawnionej stawki muszą zachować ważny klucz schematu zapasowego, który staje się aktywny.

- **Obliczenie kworum.** Użyć tego samego widoku uprawnionej stawki co przy pozostałych zmianach schematu. Dla każdego uprawnionego konta sprawdzić w rejestrze z bloku rodzica, czy jego operator ma klucz zapasowy, który przetrwa pauzę na wysokości rozpatrywanego bloku. Użyć istniejącego sprawdzenia `HasKeySurvivingBreakAt`, tak jak dla producenta bloku. Stawkę danego konta doliczyć raz, jeśli operator spełnia warunek. Wymagać tego kworum zarówno przy tworzeniu, jak i przy weryfikacji bloku.
- **Zakres zmiany.** Zachować próg 1/3 stawki głosującej za pauzą, dotychczasowe sprawdzenie klucza producenta oraz tygodniowy okres unieważnialności kluczy poręczonych przez schemat podstawowy.
- **Kryterium odbioru.** Przy spełnionych pozostałych warunkach blok z pauzą jest odrzucany, jeżeli wszyscy operatorzy mają zarejestrowany klucz zapasowy, ale po pauzie ważne klucze zachowa mniej niż 2/3 stawki. Dokładnie 2/3 stawki z kluczami odpornymi na tę pauzę wystarcza do spełnienia nowego warunku.

## B2 i B6. Decyzja o pominięciu poprawek

B2 opisuje zaobserwowany problem synchronizacji na wolnym lub stratnym łączu. B6 dotyczy sposobu aktualizowania reguł działającej sieci. W ocenie projektu oba punkty pozostają poza zakresem podatności protokołu QWID. Pomijamy proponowane zmiany w obu przypadkach, ponieważ oceniamy, że dodatkowa złożoność prawdopodobnie przysporzyłaby więcej nowych problemów, niż rozwiązałaby obecnych.

## B7. Weryfikacja współbieżności i próby wielowęzłowe

Na etapie usuwania podatności dodano do CI drugi przebieg testów Go z detektorem wyścigów danych (`go test -race -count=1`). Obejmuje te same pakiety co zwykły przebieg. Wykryty wyścig powoduje błąd zadania CI.

Optymalizacja i próby na wielu węzłach pozostają zaplanowane. W próbach sieciowych należy uwzględnić wielu walidatorów i atesterów, głębokie forki, odtworzenie zachowanego sufiksu, wybór gałęzi z bonusem atestacji, głosowania nad schematami, zmianę operatora oraz odzyskiwanie klucza pod obciążeniem. B7 pozostaje otwarte.

## S1. Limit czasu TCP na bezczynnym łączu

S1 klasyfikujemy jako kwestię niezawodności transportu poza zakresem podatności protokołu. Pozostawiamy obecny limit 30 sekund bez zmian w kodzie. Wpływ tego ustawienia na częstość rozłączeń można ocenić podczas prób wielowęzłowych.

## S2–S9. Poprawki do wykonania

| Punkt | Zakres poprawki i warunek odbioru |
|---|---|
| S2. Egzekwowanie bana w P2P | Przy nałożeniu bana zamknąć także istniejące połączenia wychodzące do zbanowanego adresu transportowego. Objąć banem ponowienia oraz próbę rozpoczętą przed banem, tak aby do jego wygaśnięcia żaden kanał do tego adresu nie wrócił do użycia. |
| S3. Odbiór skompresowanych ciał transakcji | Przed dekompresją ramki `bz` sprawdzić, czy węzeł oczekuje ciał od tego peera. Niezamówioną odpowiedź odrzucić przed rozpakowaniem. Przy oczekiwanej odpowiedzi zachować limit rozmiaru, limit równoległych operacji i weryfikację otrzymanych ciał względem żądania. |
| S4. Stan cofniętej wpłaty | Wyznaczać `final` z uwzględnieniem tego, czy dane uznanie wpłaty nadal należy do kanonicznego łańcucha według stanu indeksu użytego do odpowiedzi. Po cofnięciu wpłaty odczyt od pustego lub zapisanego kursora ma przy historycznym uznaniu zwrócić `final: false`, także gdy zdarzenie cofnięcia przypada na następną stronę. Zachować kolejność zdarzeń i kursory. |
| S5. Dane kontraktu w portfelu — wykonano | Dla niepustego pola danych kontraktu błąd dekodowania ma kończyć żądanie przed podpisaniem i wysłaniem transakcji. Sprawdzić, że błędny zapis hex nie prowadzi do podpisania zwykłego przelewu, a prawidłowe dane trafiają do transakcji w całości. |
| S6. Lokalne anulowanie i wycena | Rozpoznać `quote` przed wykonaniem operacji zmieniającej stan. Wycena ma pozostawiać transakcję w puli. Przy lokalnym usunięciu pokazać użytkownikowi przed potwierdzeniem, że inny węzeł nadal może włączyć transakcję do bloku. Zachować odrębne reguły anulowania escrow. |
| S7. Sprzątanie lokalnej puli | Po zastosowaniu bloku usuwać z puli także zwykłe transakcje, na które nadawca utracił pokrycie. Stosować istniejące reguły oceny wydatków i ograniczyć pracę na blok, zapewniając postęp między blokami. Sprawdzić odzyskanie miejsc na węźle nieprodukującym oraz zachowanie transakcji, na które nadal wystarcza środków. |
| S8. Limitowanie publicznego API | Ograniczyć udział jednego zakresu źródłowego w tabeli limitów, zanim kolejne adresy zajmą wspólną pulę wpisów. Zachować ograniczenie pamięci i naliczone limity. Sprawdzić, że rotacja adresów w jednym zakresie IPv6 nie odbiera klientowi z innego zakresu możliwości pierwszego żądania. |
| S9. Dostęp indeksu wpłat do RPC | Zapewnić indekserowi niezależną przepustowość RPC przy ograniczonej współbieżności publicznych odczytów. Ograniczyć liczbę wywołań lub ich współbieżność przy pobieraniu listy walidatorów. Pod obciążeniem sprawdzić postęp indeksu wpłat i kompletną odpowiedź `/v1/validators` dla dużej liczby stakerów. |

## S10. Zaakceptowane ograniczenie odzyskiwania konta

Po ponownej aktywacji schematu podstawowego właściciel już otwartego konta może trwale utracić możliwość dysponowania środkami, jeśli nie zarejestrował na czas klucza nowego schematu i nie ma skutecznej ścieżki odzyskiwania. Akceptujemy ten przypadek. Na etapie upraszczania kodu i usuwania podatności dodatkowa ścieżka autoryzacji dla tego wyjątku wprowadziłaby ryzyko dla pozostałych kont.

Zakładamy, że pauza i zmiana schematu będą rzadkie. Przy takim zdarzeniu komunikat dla wszystkich użytkowników powinien wyraźnie wskazać, kogo dotyczy zmiana, jaki klucz trzeba zarejestrować przed przełączeniem oraz kiedy brak działania grozi trwałą utratą dostępu. README opisuje rejestrację nowego klucza oraz warunki odzyskania konta po przełączeniu. [Instrukcja rejestracji i odzyskiwania](../../README.md#case-1-your-keys-scheme-is-paused-or-replaced-your-spares-still-works)

## Usterki niskie do poprawy teraz

1. **Błąd odczytu przy `BLOCKHASH`.** We wszystkich czterech kontekstach EVM zachować zero przewidziane przez reguły instrukcji dla wysokości poza dozwolonym zakresem. Gdy wymagany hash nie daje się odczytać z lokalnej bazy, zgłosić błąd lokalny. Przy przetwarzaniu bloku zatrzymać wykonanie przed utrwaleniem stanu i nie karać peera. Sprawdzić oba przypadki, w tym ponowne przetworzenie bloku po ustąpieniu błędu.
2. **Cofanie rejestru kluczy po nieudanym bloku w paczce.** Uwzględnić najwyższy wpis dziennika rejestracji, także gdy wyprzedza ostatni zapisany blok. Zachować obsługę starszych baz bez znacznika wysokości dziennika. Po cofnięciu rejestr ma od razu odpowiadać wysokości docelowej, również gdy nieudany blok zdążył zapisać klucz.
3. [x] **Pamięć porzuconych forków.** Po usunięciu wygasłych wpisów odświeżać znany fork w miejscu. Gdy mapa nadal zawiera 64 wpisy, dodanie nowego forka ma usunąć tylko najstarszy wpis. Sprawdzić zarówno dodanie 65. forka, jak i ponowne oznaczenie znanego forka przy pełnej mapie.
4. [x] **Numeryczny odbiorca przelewu w obu formularzach.** Na stronie i w web UI dopuścić skrót numeru konta delegowanego wyłącznie w zakresie 1–255. Odrzucić zero, liczby ujemne i wartości powyżej 255 przed podpisaniem transakcji. Sprawdzić obie granice oraz dotychczasową obsługę pełnych adresów.

## Proste, mniej pilne poprawki

1. [x] **Opis reguły operatora v2.** Doprecyzować w `CLAUDE.md`, kiedy operator traci rolę od razu. W v2, gdy łączna stawka konta delegowanego osiąga minimum węzła, dotychczasowy operator musi nadal mieć status operatora i własną stawkę co najmniej równą temu minimum. Odróżnić ten przypadek od zmiany operatora z jednodniowym opóźnieniem.
2. [x] **Komentarz przy prekompilacji wyroczni.** W `core/evm/contracts_qwid.go` podać jednostkę ceny zgodną z jej wyliczeniem oraz wskazać, z którego bloku pochodzi cena widoczna dla kontraktu. Zweryfikować opis względem ścieżki ustawiającej `contractOraclePrice()` i poprawić przykład Solidity.
3. [x] **Obliczenie `producerShare`.** Zabezpieczyć pośrednie mnożenie nagrody przez udział producenta przed przepełnieniem `int64`. Zachować dotychczasowe zaokrąglenie przy dzieleniu przez 1000. Sprawdzić wynik dla zwykłej nagrody i wartości granicznej.
4. [x] **SYNC-RC1.** Uruchamiać trzyminutową przerwę po przyjęciu żądania ponownego połączenia. Odmowa powinna pozwalać na kolejną próbę, a równoległe wywołania powinny prowadzić do najwyżej jednego ponowienia dla danego peera i kanału. Zweryfikować razem z obsługą ponowień w B3.

**Weryfikacja wykonanych poprawek.** Wybrane testy Go przeszły w pakietach bloków, usług, synchronizacji, TCP i obu formularzy. Testy regresji obejmują odświeżenie wpisu w pełnej mapie forków, dodanie 65. wpisu, udział producenta przy maksymalnym `int64` oraz ponowienie po odmowie odzyskania kanału.

## DEX 3/4 i adres 512. Decyzja dotycząca pola `Amount`

Dla operacji DEX 3 i 4 oraz dla adresu 512 pole `Amount` musi wynosić 0. Zgłoszenie zamykamy bez zmian w kodzie.

## Minimalna długość hasła portfela

Pozostawiamy minimum 8 znaków. Za wybór odpowiednio silnego hasła i ochronę danych dostępowych odpowiada użytkownik. Zgłoszenie zamykamy bez zmian w kodzie.

## Budżet weryfikacji transakcji przez RPC (`TRAN`)

Wprowadzić lokalny budżet wspólny dla wszystkich połączeń RPC węzła, rozliczany według liczby transakcji kierowanych do kosztownej weryfikacji. Proponowana wartość początkowa to `2 × MaxTransactionsPerBlock` na 10 sekund, obecnie 10 000 transakcji. Odpowiada istniejącej skali budżetu gossip. RPC powinno mieć osobny licznik, aby obciążenie strony nie zużywało puli przewidzianej dla ruchu P2P.

Po odczytaniu rozmiaru paczki zarezerwować budżet dla całej paczki przed kosztownymi kontrolami i przed przyjęciem pierwszej transakcji do puli. Nieudana weryfikacja również zużywa budżet. Przy braku miejsca zwrócić od razu informację o przeciążeniu i możliwości ponowienia, bez częściowego przyjęcia paczki.

Przed doborem wartości docelowej zmierzyć czas weryfikacji i opóźnienie zwykłego zgłoszenia portfela przy równoczesnym ruchu ze strony. Sprawdzić przyjęcie pełnej prawidłowej paczki przy wolnym budżecie, egzekwowanie wspólnego limitu przez wiele połączeń i wznowienie obsługi po odnowieniu budżetu.

## Zgodność kluczy operatora ze schematami obowiązującymi na danej wysokości

Przy sprawdzaniu kluczy operatora dla stakingu (`HasOperatorKeysAsOf`) wymagać, aby dla każdego z dwóch slotów operator miał zarejestrowany klucz oznaczony właściwym slotem i nazwą schematu obowiązującego w tym slocie. Przy pobieraniu pojedynczego klucza przez `LoadPubKeyWithPrimaryAsOf` również sprawdzać nazwę schematu wymaganego przez daną operację. Dla danych historycznych ustalać konfigurację według ocenianego bloku, z zachowaniem dotychczasowej wysokości odczytu rejestru.

**Kryterium odbioru.** Po wymianie schematu zapasowego z B na C stary klucz B nie spełnia warunku dla C, nawet jeśli nadal widnieje w rejestrze jako zapasowy. Rejestracja klucza C we właściwym slocie spełnia ten warunek. Przy weryfikacji wcześniejszego bloku, w którym obowiązywał B, czytnik nadal wybiera klucz B.

## Zmiana zobowiązania odzyskiwania po rotacji klucza

Przy zwykłej zmianie zobowiązania już otwartego konta weryfikator ma uznawać podpis wyłącznie pod aktualnym kluczem konta dla aktywnego schematu podpisu. Klucz ustala się z rejestru według stanu rodzica ocenianego bloku, również gdy transakcja niesie klucz tego samego schematu. Po zastąpieniu K1 przez K2 sam wpis historyczny K1 nie daje prawa do podpisania kolejnej zmiany. Tygodniowy termin dotyczy wejścia w życie nowego zobowiązania.

**Kryterium odbioru.** Gdy K2 zastąpił K1 w stanie rodzica, odrzucić zmianę podpisaną K1, również zgłoszoną do puli przed rotacją. Przy spełnieniu pozostałych reguł zaakceptować zmianę podpisaną K2. Przy odtwarzaniu bloku sprzed rotacji oceniać podpis według klucza aktualnego dla tamtego bloku. Zakres poprawki obejmuje zwykłą zmianę zobowiązania istniejącego konta.

## Treści zależne od Chain ID

Chain ID równy `1` oznacza mainnet QWID. Każdy inny skonfigurowany Chain ID oznacza testnet. Strona, komunikaty faucetu i szablony e-maili mają dobierać tekst do Chain ID sieci obsługiwanej przez usługę.

**Kryterium odbioru.** Dla Chain ID `1` użytkownik widzi treści mainnetowe zarówno na stronie, jak i w otrzymanym e-mailu. Dla Chain ID różnego od `1` te same ścieżki wyraźnie wskazują testnet i opisują środki jako testowe.
