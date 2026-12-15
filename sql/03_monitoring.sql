USE [sewingiot];
GO
-- Monitoring alat dan nilai terakhir (UTC / WIB)
SELECT DeviceIEEE,FriendlyName,LastOutputTotal,LastLogin,LastRFID,
 DATEADD(HOUR,7,LastSeenUtc) AS LastSeenWIB,LastStatus FROM dbo.Zigbee_DeviceState;
GO
-- Detail output terbaru dan status validasi operator
SELECT TOP(100) ID, DATEADD(HOUR,7,EventTimeUtc) AS WaktuWIB,
 DeviceIEEE,RFID,NIK,Nama,Factory,Line,Proses,
 DeviceTotal,QtyDelta AS OutputPCS,RecordStatus
 FROM dbo.Zigbee_OutputLog ORDER BY ID DESC;
GO
-- Ringkasan output diterima hari ini WIB
SELECT * FROM dbo.vw_Zigbee_DailyOutput
WHERE TanggalWIB=CONVERT(date,DATEADD(HOUR,7,SYSUTCDATETIME()))
ORDER BY Factory,Line,Nama;
GO
-- Output yang perlu diverifikasi
SELECT TOP(100) * FROM dbo.Zigbee_OutputLog WHERE RecordStatus='UNASSIGNED' ORDER BY ID DESC;
GO
-- Riwayat login/logout, peringatan
SELECT TOP(100) ID,DATEADD(HOUR,7,EventTimeUtc) WaktuWIB,
 DeviceIEEE,EventType,RFID,DeviceTotal,Note FROM dbo.Zigbee_DeviceEvent ORDER BY ID DESC;
GO
