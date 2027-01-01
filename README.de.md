<img src="assets/github/voltshare.png" align="right" width="130" alt="Voltshare-Logo" />

# evcc mit Voltshare

**Teile deine Wallbox mit deinen Nachbarn.** [English version](README.md)

Deine Wallbox steht die meiste Zeit ungenutzt da. Mit Voltshare lädst du Nachbarn, Freunde, Gäste oder dein Team zum Laden ein, kostenlos oder zu deinem Preis. Du bestimmst, wer laden darf, was es kostet und wie bezahlt wird.

Dieses Repository ist ein Fork von [evcc](https://github.com/evcc-io/evcc), dem freien Energiemanager für das Laden mit Solarstrom. Es kann alles, was evcc kann, und verbindet evcc zusätzlich mit der Voltshare-App.

## Was du damit machen kannst

- **Leute einladen:** per E-Mail, Einladungslink oder QR-Aufkleber an der Wallbox. Oder du zeigst deine Wallbox im Marktplatz, damit Leute aus der Nähe anfragen können.
- **Kostenlos oder gegen Geld laden lassen:** gratis für Familie und Freunde oder mit je einem Preis pro kWh für Solarstrom und für Netzstrom.
- **Direkt bezahlt werden:** per Zahlungslink, bar oder über den Monatsbericht. Das Geld geht direkt von deinem Gast an dich.
- **Die Kontrolle behalten:** Öffnungszeiten festlegen, jeden Ladevorgang deiner Gäste sehen und Zugänge jederzeit entziehen.
- **Dein eigenes Auto mit Solarstrom laden,** wie du es von evcc kennst, und in der App verfolgen.

Mehr über Voltshare: **[voltshare.de](https://voltshare.de)**

> **Stand:** Voltshare wird gerade für den ersten öffentlichen Test vorbereitet. Die App ist noch nicht in den App-Stores.

## So funktioniert es

1. Du betreibst diese evcc-Version bei dir zu Hause, zum Beispiel auf einem Raspberry Pi, einem NAS oder in Home Assistant.
2. Du richtest deine Wallbox in evcc ein.
3. Du öffnest Konfiguration, Voltshare, schaltest die Verbindung ein und scannst den QR-Code mit der Voltshare-App.
4. Du lädst deinen ersten Gast ein.

Dein evcc baut die Verbindung zu Voltshare selbst auf, du musst also keinen Port im Router öffnen. Solange du die Verbindung nicht einschaltest, wird nichts an Voltshare gesendet. Ob die App auch deine evcc-Konfiguration ändern darf, stellst du getrennt ein.

## Installation

**Home Assistant OS:** Trage diese Adresse als App-Repository ein und installiere danach „evcc with Voltshare“:

```
https://github.com/j54j6/evcc_voltshare#homeassistant
```

**Docker:**

```sh
docker run -d --name evcc --restart unless-stopped --network host -v evcc-data:/data ghcr.io/j54j6/evcc-voltshare:latest
```

Öffne dann `http://<Adresse des Geräts>:7070`. Betreibe nicht gleichzeitig ein zweites evcc für dieselbe Wallbox.

Beide Wege brauchen das Image `ghcr.io/j54j6/evcc-voltshare`. Es wird mit dem ersten öffentlichen Test veröffentlicht.

## Verhältnis zu evcc

Voltshare ist ein unabhängiges Projekt und gehört nicht zu evcc. Bitte melde Probleme mit Voltshare [hier](https://github.com/j54j6/evcc_voltshare/issues) und nicht beim evcc-Projekt. Geräte, die bei evcc einen Sponsor-Token brauchen, brauchen ihn auch hier. Wenn dir evcc gefällt, [unterstütze es](https://docs.evcc.io/en/docs/sponsorship) bitte.

Die ursprüngliche Beschreibung von evcc und die Lizenz stehen in der [englischen README](README.md).
