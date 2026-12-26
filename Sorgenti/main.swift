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

    func applicationDidFinishLaunching(_ n: Notification) {
        let uc = WKUserContentController()
        uc.add(self, name: "scegli")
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
            errore("Il motore non parte: \(error.localizedDescription)")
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
            errore("Il motore non risponde.")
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
        let p = NSOpenPanel()
        p.allowsMultipleSelection = true
        p.canChooseDirectories = false
        p.message = "Scegli uno o più file ADIF (.adi, .adif)"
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
            voce("Informazioni su \(nome)", #selector(NSApplication.orderFrontStandardAboutPanel(_:))),
            .separator(),
            voce("Impostazioni…", nil, ",", js: "openSettings()"),
            voce("Controlla aggiornamenti…", nil, js: "checkUpdates()"),
            voce("☕ Buy me a Coffee…", nil, js: "openCoffee()"),
            .separator(),
            voce("Nascondi \(nome)", #selector(NSApplication.hide(_:)), "h"),
            voce("Esci da \(nome)", #selector(NSApplication.terminate(_:)), "q"),
        ]))
        barra.addItem(menu("File", [
            voce("Leggi tutte le sorgenti", nil, "r", js: "readAll()"),
            voce("Sincronizza", nil, "s", js: "syncNow()"),
            voce("Aggiorna log finale", nil, "e", js: "exportADI()"),
            .separator(),
            voce("Chiudi finestra", #selector(NSWindow.performClose(_:)), "w"),
        ]))
        barra.addItem(menu("Composizione", [
            voce("Annulla", Selector(("undo:")), "z"),
            voce("Ripeti", Selector(("redo:")), "z", [.command, .shift]),
            .separator(),
            voce("Taglia", #selector(NSText.cut(_:)), "x"),
            voce("Copia", #selector(NSText.copy(_:)), "c"),
            voce("Incolla", #selector(NSText.paste(_:)), "v"),
            voce("Seleziona tutto", #selector(NSText.selectAll(_:)), "a"),
            .separator(),
            voce("Cerca", nil, "f", js: "$('q').focus();$('q').select()"),
        ]))
        let finestra = menu("Finestra", [
            voce("Contrai", #selector(NSWindow.performMiniaturize(_:)), "m"),
            voce("Ridimensiona", #selector(NSWindow.performZoom(_:))),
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
