# evcc with Voltshare

## Before you start

- Stop the official evcc app and switch off "Start on boot" there. Both use port 7070 and would control the same wallbox against each other.
- This app has its own database. Your existing evcc setup is neither changed nor taken over.

## Set up

1. Start the app and open the user interface.
2. Set an administrator password and add your wallbox, meters and vehicles. The [evcc documentation](https://docs.evcc.io/en/) explains every device.
3. Open Configuration, Voltshare and switch the connection on.
4. Scan the QR code with the Voltshare app to pair your wallbox.

Whether the Voltshare app may also change the evcc configuration is a separate switch on the same page. Charging control works either way.

## Options

- `sqlite_file`: path of the evcc database.
- `config_file`: optional `evcc.yaml` in the configuration folder of this app. Without the file, evcc is set up in the user interface.

## Help

Problems with Voltshare: [github.com/j54j6/evcc_voltshare](https://github.com/j54j6/evcc_voltshare). Please do not report them to the evcc project.
