/* GGI Sewing — custom cluster auth
   EP12 AI output_total | EP13 cluster 0xFC10 identity/auth
*/
import {Zcl} from 'zigbee-herdsman';
import * as exposes from 'zigbee-herdsman-converters/lib/exposes';
import {deviceAddCustomCluster} from 'zigbee-herdsman-converters/lib/modernExtend';

const e = exposes.presets;
const ea = exposes.access;

const GGI_CLUSTER = 'ggiAuth';
const GGI_CLUSTER_ID = 0xFC10;

const ggiCluster = deviceAddCustomCluster(GGI_CLUSTER, {
    name: GGI_CLUSTER,
    ID: GGI_CLUSTER_ID,
    attributes: {
        authPayload: {name: 'authPayload', ID: 0x0001, type: Zcl.DataType.CHAR_STR},
        nik: {name: 'nik', ID: 0x0002, type: Zcl.DataType.CHAR_STR, write: true},
        loginStatus: {name: 'loginStatus', ID: 0x0003, type: Zcl.DataType.UINT8, write: true},
        operatorName: {name: 'operatorName', ID: 0x0004, type: Zcl.DataType.CHAR_STR, write: true},
        processName: {name: 'processName', ID: 0x0005, type: Zcl.DataType.CHAR_STR, write: true},
    },
    commands: {},
    commandsResponse: {
        authRequest: {
            name: 'authRequest',
            ID: 0x01,
            parameters: [{name: 'payload', type: Zcl.DataType.CHAR_STR}],
        },
    },
});

function parseAuthPayload(raw) {
    const text = String(raw ?? '').trim();
    const parts = text.split('|');
    if (parts.length !== 2) {
        console.log(`[GGI] INVALID AUTH PAYLOAD = ${text}`);
        return;
    }
    const action = Number(parts[0]);
    const rfid = String(parts[1] || '').trim();
    if ((action !== 0 && action !== 1 && action !== 2) || !rfid) return;
    return {
        auth_event: Date.now(),
        auth_action: action,
        rfid_user: rfid,
        auth_payload: text,
    };
}

async function writeGgi(endpoint, payload) {
    // Named cluster dulu; fallback numeric cluster ID / attr ID
    try {
        await endpoint.write(GGI_CLUSTER, payload, {disableDefaultResponse: true});
        return true;
    } catch (e1) {
        console.warn('[GGI] write named cluster failed:', e1?.message || e1);
    }
    try {
        await endpoint.write(GGI_CLUSTER_ID, payload, {disableDefaultResponse: true});
        return true;
    } catch (e2) {
        console.warn('[GGI] write numeric cluster failed:', e2?.message || e2);
    }
    // Fallback terakhir: attr ID numerik (loginStatus=0x0003)
    if (Object.prototype.hasOwnProperty.call(payload, 'loginStatus')) {
        try {
            await endpoint.write(
                GGI_CLUSTER_ID,
                {3: {value: Number(payload.loginStatus) ? 1 : 0, type: Zcl.DataType.UINT8}},
                {disableDefaultResponse: true},
            );
            return true;
        } catch (e3) {
            console.warn('[GGI] write loginStatus raw failed:', e3?.message || e3);
        }
    }
    return false;
}

const analogToState = {
    cluster: 'genAnalogInput',
    type: ['attributeReport', 'readResponse'],
    convert: (model, msg) => {
        if (msg.data?.presentValue === undefined || msg.data?.presentValue === null) return;
        if (msg.endpoint.ID !== 12) return;
        return {output_total: Math.round(Number(msg.data.presentValue))};
    },
};

const authPayloadReport = {
    cluster: GGI_CLUSTER,
    type: ['attributeReport', 'readResponse'],
    convert: (model, msg) => {
        if (msg.endpoint.ID !== 13) return;
        const raw = msg.data?.authPayload ?? msg.data?.['1'];
        if (raw === undefined) return;
        console.log('[GGI] authPayload report:', raw);
        return parseAuthPayload(raw);
    },
};

// Cluster bisa muncul sebagai angka 64528 (0xFC10) bila definition belum terpasang penuh
const authPayloadReportNumeric = {
    cluster: GGI_CLUSTER_ID,
    type: ['attributeReport', 'readResponse'],
    convert: (model, msg) => {
        if (msg.endpoint.ID !== 13) return;
        const raw = msg.data?.authPayload ?? msg.data?.['1'];
        if (raw === undefined) return;
        console.log('[GGI] authPayload report(num):', raw);
        return parseAuthPayload(raw);
    },
};

const authRequestCmd = {
    cluster: GGI_CLUSTER,
    type: ['commandAuthRequest'],
    convert: (model, msg) => {
        if (msg.endpoint.ID !== 13) return;
        return parseAuthPayload(msg.data?.payload);
    },
};

const authResponse = {
    key: ['nik', 'operator_name', 'process_name', 'login_status'],
    convertSet: async (entity, key, value, meta) => {
        if (key !== 'login_status') {
            return {state: {[key]: value}};
        }

        const endpoint = meta.device.getEndpoint(13);
        if (!endpoint) throw new Error('GGI: endpoint 13 missing — hapus device & join ulang');

        const login_status = Number(value) ? 1 : 0;
        const msg = meta.message || {};
        const nik = String(msg.nik ?? '').trim().slice(0, 64);
        const operator_name = String(msg.operator_name ?? '').trim().slice(0, 64);
        const process_name = String(msg.process_name ?? '').trim().slice(0, 64);

        // loginStatus DULU — unlock ESP sebelum string (sering timeout ED)
        console.log(`[GGI] writing loginStatus=${login_status} nik=${nik} nama=${operator_name}`);
        const okLogin = await writeGgi(endpoint, {loginStatus: login_status});
        if (!okLogin) throw new Error('GGI: failed to write loginStatus');

        if (login_status === 1) {
            if (nik) await writeGgi(endpoint, {nik});
            if (operator_name) await writeGgi(endpoint, {operatorName: operator_name});
            if (process_name) await writeGgi(endpoint, {processName: process_name});
        }

        return {
            state: {
                login_status,
                nik: login_status ? nik : '',
                operator_name: login_status ? operator_name : '',
                process_name: login_status ? process_name : '',
            },
        };
    },
};

export default {
    // Paksa match device test + model firmware
    fingerprint: [
        {modelID: 'GGI_SEWING_OUTPUT_C6', manufacturerName: 'GGI Robotics'},
        {ieeeAddr: '0x10bda3fffe9ebbc4'},
    ],
    zigbeeModel: ['GGI_SEWING_OUTPUT_C6'],
    model: 'GGI_SEWING_OUTPUT_C6',
    vendor: 'GGI Robotics',
    description: 'Sewing RFID login — custom cluster auth',
    extend: [ggiCluster],
    fromZigbee: [analogToState, authPayloadReport, authPayloadReportNumeric, authRequestCmd],
    toZigbee: [authResponse],
    meta: {multiEndpoint: true},
    endpoint: () => ({default: 12, auth: 13}),
    configure: async (device) => {
        try {
            const ep = device.getEndpoint(12) || device.getEndpoint(13);
            if (ep) await ep.read('genBasic', ['manufacturerName', 'modelId']);
        } catch (_) {}
    },
    exposes: [
        e.numeric('output_total', ea.STATE).withUnit('pcs'),
        e.text('auth_payload', ea.STATE),
        e.numeric('auth_event', ea.STATE),
        e.numeric('auth_action', ea.STATE).withValueMin(0).withValueMax(1),
        e.text('rfid_user', ea.STATE),
        e.text('nik', ea.ALL),
        e.text('operator_name', ea.ALL),
        e.text('process_name', ea.ALL),
        e.numeric('login_status', ea.ALL).withValueMin(0).withValueMax(1),
    ],
};
