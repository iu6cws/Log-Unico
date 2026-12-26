// Log Unico: finestra nativa macOS. Il lavoro lo fa il motore in Go (cartella engine),
// avviato qui dentro e chiuso insieme all'app. IU6CWS

import Cocoa
import WebKit

@MainActor
final class App: NSObject, NSApplicationDelegate, NSWindowDelegate, WKScriptMessageHandler {
    var window: NSWindow!
    var web: WKWebView!
    let motore = Process()
    let ingresso = Pipe()   // finché resta aperto, il motore lavora
    let uscita = Pipe()
    let nome = "Log Unico"
    // Lingua dei menu: all'inizio quella dell'ultima volta o del Mac, poi quella scelta nell'app.
    var inglese = (UserDefaults.standard.string(forKey: "lingua") ?? Locale.preferredLanguages.first ?? "en").hasPrefix("it") == false

    func L(_ it: String, _ en: String) -> String { inglese ? en : it }

    func applicationDidFinishLaunching(_ n: Notification) {
        let uc = WKUserContentController()
        uc.add(self, name: "scegli")
        uc.add(self, name: "lingua")
        let conf = WKWebViewConfiguration()
        conf.userContentController = uc
        web = WKWebView(frame: NSRect(x: 0, y: 0, width: 1440, height: 860), configuration: conf)

        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1440, height: 860),
                          styleMask: [.titled, .closable, .miniaturizable, .resizable],
                          backing: .buffered, defer: false)
        window.title = nome
        window.minSize = NSSize(width: 1180, height: 640)
        window.contentView = web
        window.delegate = self
        window.isReleasedWhenClosed = false
        window.center()
        window.setFrameAutosaveName("FinestraLogUnico")
        window.makeKeyAndOrderFront(nil)
        creaMenu()
        NSApp.activate(ignoringOtherApps: true)
        avviaMotore()
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ s: NSApplication) -> Bool { true }

    func applicationWillTerminate(_ n: Notification) {
        if motore.isRunning { motore.terminate() }
    }

    // MARK: motore

    func avviaMotore() {
        guard let exe = Bundle.main.executableURL else { return }
        motore.executableURL = exe.deletingLastPathComponent().appendingPathComponent("logunico-engine")
        motore.arguments = ["-child"]
        motore.standardInput = ingresso
        motore.standardOutput = uscita
        do {
            try motore.run()
        } catch {
            errore(L("Il motore non parte: \(error.localizedDescription)", "The engine does not start: \(error.localizedDescription)"))
            return
        }
        let lettura = uscita.fileHandleForReading
        DispatchQueue.global().async {
            // La prima riga è "READY http://127.0.0.1:porta/?t=chiave".
            var dati = Data()
            while !dati.contains(10) {
                let pezzo = lettura.availableData
                if pezzo.isEmpty { break }
                dati.append(pezzo)
            }
            let riga = String(decoding: dati, as: UTF8.self)
            DispatchQueue.main.async { self.pronto(riga) }
        }
    }

    func pronto(_ riga: String) {
        let testo = riga.trimmingCharacters(in: .whitespacesAndNewlines)
        guard testo.hasPrefix("READY "), let url = URL(string: String(testo.dropFirst(6))) else {
            errore(L("Il motore non risponde.", "The engine is not responding."))
            return
        }
        web.load(URLRequest(url: url))
    }

    func errore(_ testo: String) {
        let a = NSAlert()
        a.messageText = nome
        a.informativeText = testo
        a.runModal()
    }

    // MARK: scelta dei file .adi

    func userContentController(_ uc: WKUserContentController, didReceive m: WKScriptMessage) {
        if m.name == "lingua" {
            guard let l = m.body as? String, l == "it" || l == "en" else { return }
            UserDefaults.standard.set(l, forKey: "lingua")
            if inglese != (l == "en") {
                inglese = l == "en"
                creaMenu()
            }
            return
        }
        let p = NSOpenPanel()
        p.allowsMultipleSelection = true
        p.canChooseDirectories = false
        p.message = L("Scegli uno o più file ADIF (.adi, .adif)", "Choose one or more ADIF files (.adi, .adif)")
        guard p.runModal() == .OK else { return }
        let percorsi = p.urls.map { $0.path }
        guard let d = try? JSONSerialization.data(withJSONObject: percorsi) else { return }
        web.evaluateJavaScript("addPaths(" + String(decoding: d, as: UTF8.self) + ")", completionHandler: nil)
    }

    // MARK: menu

    func voce(_ titolo: String, _ azione: Selector?, _ tasto: String = "",
              _ mod: NSEvent.ModifierFlags = .command, js: String? = nil) -> NSMenuItem {
        let v = NSMenuItem(title: titolo, action: js != nil ? #selector(eseguiJS(_:)) : azione, keyEquivalent: tasto)
        v.keyEquivalentModifierMask = mod
        if let js = js { v.representedObject = js; v.target = self }
        return v
    }

    func menu(_ titolo: String, _ voci: [NSMenuItem]) -> NSMenuItem {
        let m = NSMenu(title: titolo)
        voci.forEach { m.addItem($0) }
        let v = NSMenuItem(title: titolo, action: nil, keyEquivalent: "")
        v.submenu = m
        return v
    }

    func creaMenu() {
        let barra = NSMenu()
        barra.addItem(menu(nome, [
            voce(L("Informazioni su \(nome)", "About \(nome)"), #selector(NSApplication.orderFrontStandardAboutPanel(_:))),
            .separator(),
            voce(L("Impostazioni…", "Settings…"), nil, ",", js: "openSettings()"),
            voce(L("Controlla aggiornamenti…", "Check for Updates…"), nil, js: "checkUpdates()"),
            voce("☕ Buy me a Coffee…", nil, js: "openCoffee()"),
            .separator(),
            voce(L("Nascondi \(nome)", "Hide \(nome)"), #selector(NSApplication.hide(_:)), "h"),
            voce(L("Esci da \(nome)", "Quit \(nome)"), #selector(NSApplication.terminate(_:)), "q"),
        ]))
        barra.addItem(menu("File", [
            voce(L("Leggi tutte le sorgenti", "Read All Sources"), nil, "r", js: "readAll()"),
            voce(L("Sincronizza", "Sync"), nil, "s", js: "syncNow()"),
            voce(L("Aggiorna log finale", "Update Final Log"), nil, "e", js: "exportADI()"),
            .separator(),
            voce(L("Chiudi finestra", "Close Window"), #selector(NSWindow.performClose(_:)), "w"),
        ]))
        barra.addItem(menu(L("Composizione", "Edit"), [
            voce(L("Annulla", "Undo"), Selector(("undo:")), "z"),
            voce(L("Ripeti", "Redo"), Selector(("redo:")), "z", [.command, .shift]),
            .separator(),
            voce(L("Taglia", "Cut"), #selector(NSText.cut(_:)), "x"),
            voce(L("Copia", "Copy"), #selector(NSText.copy(_:)), "c"),
            voce(L("Incolla", "Paste"), #selector(NSText.paste(_:)), "v"),
            voce(L("Seleziona tutto", "Select All"), #selector(NSText.selectAll(_:)), "a"),
            .separator(),
            voce(L("Cerca", "Find"), nil, "f", js: "$('q').focus();$('q').select()"),
        ]))
        let finestra = menu(L("Finestra", "Window"), [
            voce(L("Contrai", "Minimize"), #selector(NSWindow.performMiniaturize(_:)), "m"),
            voce(L("Ridimensiona", "Zoom"), #selector(NSWindow.performZoom(_:))),
        ])
        barra.addItem(finestra)
        NSApp.mainMenu = barra
        NSApp.windowsMenu = finestra.submenu
    }

    @objc func eseguiJS(_ v: NSMenuItem) {
        if let js = v.representedObject as? String { web.evaluateJavaScript(js, completionHandler: nil) }
    }
}

@main
enum Avvio {
    @MainActor static func main() {
        let app = NSApplication.shared
        let delegato = App()
        app.delegate = delegato
        app.setActivationPolicy(.regular)
        app.run()
        withExtendedLifetime(delegato) {}
    }
}
