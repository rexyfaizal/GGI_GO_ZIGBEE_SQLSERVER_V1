/*
 Menu Location: 1 operator bisa memegang lebih dari 1 proses aktif dalam 1 line/WO.
 Jalankan SETELAH 08_line_wo_process.sql. Aman dijalankan berulang (idempotent).
*/
USE [sewingiot];
GO

IF EXISTS (SELECT 1 FROM sys.indexes
            WHERE name = N'UX_Zigbee_OperatorProcess_ActiveNik'
              AND object_id = OBJECT_ID(N'dbo.Zigbee_OperatorProcess'))
BEGIN
 DROP INDEX UX_Zigbee_OperatorProcess_ActiveNik ON dbo.Zigbee_OperatorProcess;
END;
GO

IF NOT EXISTS (SELECT 1 FROM sys.indexes
                WHERE name = N'UX_Zigbee_OperatorProcess_ActiveNikProc'
                  AND object_id = OBJECT_ID(N'dbo.Zigbee_OperatorProcess'))
BEGIN
 CREATE UNIQUE INDEX UX_Zigbee_OperatorProcess_ActiveNikProc
     ON dbo.Zigbee_OperatorProcess (NIK, SmvProcessID)
  WHERE ValidToUtc IS NULL;
END;
GO

PRINT N'Multi-proses per operator aktif (unik per NIK + SmvProcessID).';
GO
