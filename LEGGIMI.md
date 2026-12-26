# Log Unico

App per Mac (Apple Silicon) e per Windows 10/11 che legge i tuoi log da più sorgenti, li unisce in un solo file ADI senza doppioni e manda a ogni destinazione i QSO che le mancano.

## Installazione su Windows

Scarica `LogUnico-1.8.0-Windows-x64.zip` dalla pagina Releases di GitHub, estrai la cartella e apri `Log Unico.exe`. Non c'è niente da installare: la finestra usa Microsoft Edge (o Chrome).

- Se compare SmartScreen, scegli "Ulteriori informazioni" e poi "Esegui comunque": il programma non è firmato.
- Se il firewall lo chiede, consenti le reti private, altrimenti l'UDP non riceve.
- Per LoTW serve TQSL installato.
- Al posto di MacLoggerDX l'app usa Log4OM 2 (vedi sotto).
- Le password sono cifrate da Windows per il tuo utente. I dati di lavoro stanno in `%LOCALAPPDATA%\LogUnico`.
- In multicast, se un altro programma ascolta la stessa porta senza multicast, uno dei due può non ricevere: fai usare a tutti il gruppo 224.0.0.1.

## Installazione su Mac

Apri il Terminale e incolla:

    cd cartella-del-progetto
    bash compila.sh

Poi trascina "Log Unico.app" in Applicazioni. Se manca la cartella `motore`, serve Go (https://go.dev/dl/) per creare il motore. L'app già pronta è nella pagina Releases di GitHub. Se la compilazione Swift dà un errore, puoi usarla nel browser con `bash apri_nel_browser.sh`.

## Lingua

L'app è in italiano e in inglese. All'inizio segue la lingua del computer; si cambia in Impostazioni › Lingua.

## Sorgenti

| Sorgente | Come legge |
|---|---|
| MacLoggerDX (Mac) | Il suo database |
| Log4OM 2 (Windows) | Il suo database SQLite, trovato da solo |
| WSJT-X e simili | Il file `wsjtx_log.adi`. Per Aurora indica il percorso in Impostazioni |
| UDP | Multicast 224.0.0.1:2237, insieme agli altri programmi, oppure una porta diretta. Formati WSJT-X, JTDX, N1MM, ADIF. I QSO ricevuti restano salvati |
| File ADIF | Trascinali nella finestra |
| QRZ | Chiave API del logbook (serve l'abbonamento) |
| LoTW | Utente e password: tutti i QSO caricati e le conferme |
| eQSL | Utente e password: le cartoline ricevute |

## Log finale e sincronizzazione

- Il log finale è un solo file: `Documenti/Log Unico/LogUnico.adi`. Con l'app aperta si aggiorna da solo quando cambia un log su questo Mac e quando arriva un QSO via UDP. QRZ, LoTW ed eQSL vengono riletti ogni 12 ore (si cambia in Impostazioni).
- In automatico il file non perde mai QSO: se una sorgente non si legge, resta com'è e l'app lo segnala. La versione di ogni giorno resta nella cartella `Backup` accanto.
- **Sincronizza** rilegge tutto, aggiorna il log finale e chiede dove riportare quello che manca. Niente parte verso gli altri log senza la tua conferma.

| Log | QSO mancanti | Dati mancanti nei QSO già presenti |
|---|---|---|
| MacLoggerDX (Mac) | Sì: se il programma è chiuso, lo apre l'app | Sì, con il programma chiuso: solo caselle vuote, dopo una copia del log |
| Log4OM 2 (Windows) | Sì, via UDP: se il programma è chiuso, lo apre l'app | Sì, con il programma chiuso: solo caselle vuote, dopo una copia del log |
| QRZ | Sì | Sì, solo per i QSO non ancora confermati |
| LoTW | Sì, con TQSL | No: LoTW non lo permette |
| File .adi indicati in Impostazioni (WSJT-X, Aurora) | Sì | Sì, dopo una copia del file |
| eQSL | No: solo lettura | No |

## Log4OM 2 (Windows)

- **Lettura**: l'app trova da sola il database SQLite usato da Log4OM e lo apre in sola lettura. Se non lo trova, scrivi il percorso in Impostazioni. I database MySQL non si leggono: esporta un file ADIF.
- **QSO mancanti**: arrivano a Log4OM via UDP. In Log4OM apri Settings › Program Configuration › Software integration › Connections e aggiungi una connessione UDP INBOUND di tipo ADIF_MESSAGE sulla porta 2235. L'app controlla nel log che il primo QSO sia arrivato, poi ricontrolla ogni 20.
- **Dati mancanti** (locatore, nome, rapporti, conferme LoTW ed eQSL): solo nelle caselle vuote, con Log4OM chiuso e dopo una copia del database.

## Regole di unione

- Stesso QSO = stesso nominativo, stessa banda, modo compatibile, orario entro 5 minuti (si cambia in Impostazioni). Per eQSL valgono 30 minuti.
- I dati vengono presi nell'ordine: MacLoggerDX o Log4OM, WSJT-X, UDP, file, QRZ, LoTW, eQSL. Le sorgenti seguenti riempiono solo i campi vuoti; le conferme si sommano.
- I record nati da un'importazione eQSL si riconoscono perché manca il rapporto ricevuto e la frequenza è generica (14.100, 7.040, 21.150...). Se esiste il QSO vero, vince quello. Se sono soli, restano nel file ADI con `APP_LOGUNICO_DA_EQSL` = Y, ma non vengono mandati a nessuno in automatico.

## Destinazioni

- **MacLoggerDX o Log4OM chiuso**: l'app lo apre, aspetta che sia pronto e poi manda. "Completa i dati" invece si fa sempre a programma chiuso.
- **MacLoggerDX**: comando AppleScript `importADIF`. Dopo il primo QSO l'app controlla che sia arrivato nel log; se no si ferma e prepara il file da importare a mano.
- **QRZ**: aggiunge soltanto, non sovrascrive mai.
- **LoTW**: firma e carica con TQSL. Se il certificato ha una password, toglila in TQSL oppure usa "Solo file" e firma a mano.
- **UDP**: manda i QSO mostrati nell'elenco a un indirizzo o a un gruppo multicast (per esempio 224.0.0.1). UDP non dà conferma di ricezione.

Le password stanno nel Portachiavi. I dati di lavoro stanno in `~/Library/Application Support/LogUnico`.

## Aggiornamenti

- Una volta al giorno l'app controlla se su GitHub c'è una versione nuova e mostra un avviso in alto. Si può controllare anche da Impostazioni o, su Mac, dal menu Log Unico.
- Con "Aggiorna" scarica la versione nuova, ne verifica l'impronta SHA-256, la installa e si riapre. Mai durante un invio.
- In Impostazioni puoi farla installare da sola quando apri l'app, oppure spegnere il controllo.
- La versione precedente resta nella cartella dati, in `aggiornamento/precedente`.
- Dalla 1.4.0 o più vecchia bisogna installare la 1.5.0 a mano, una volta sola.

Per pubblicare una versione: crea su GitHub la Release `vX.Y.Z` con `LogUnico-X.Y.Z-Windows-x64.zip` e `LogUnico-X.Y.Z-macOS-arm64.zip`. I nomi devono essere esattamente questi.

## Modificare il motore

Il motore è in `engine` (Go). Dopo una modifica: `bash compila.sh motore`.

## Sostieni il progetto

Il pulsante **☕ Buy me a Coffee** apre https://ko-fi.com/iu6cws: è un'offerta volontaria.
