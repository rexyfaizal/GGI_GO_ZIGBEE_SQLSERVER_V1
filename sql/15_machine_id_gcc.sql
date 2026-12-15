/*
 Simpan machine_id / machine_process_id dari API GCC ke OperatorProcess (+ snapshot).
 Jalankan di SSMS setelah sql/13_gcc_api.sql. Idempotent.
*/
USE [sewingiot];
GO

IF COL_LENGTH(N'dbo.Zigbee_OperatorProcess', N'MachineID') IS NULL
BEGIN
 ALTER TABLE dbo.Zigbee_OperatorProcess ADD MachineID NVARCHAR(50) NULL;
END;
GO

IF COL_LENGTH(N'dbo.Zigbee_OperatorProcess', N'MachineProcessID') IS NULL
BEGIN
 ALTER TABLE dbo.Zigbee_OperatorProcess ADD MachineProcessID NVARCHAR(80) NULL;
END;
GO

IF COL_LENGTH(N'dbo.Zigbee_SmvTargetSnapshot', N'MachineID') IS NULL
BEGIN
 ALTER TABLE dbo.Zigbee_SmvTargetSnapshot ADD MachineID NVARCHAR(50) NULL;
END;
GO

IF COL_LENGTH(N'dbo.Zigbee_SmvTargetSnapshot', N'MachineProcessID') IS NULL
BEGIN
 ALTER TABLE dbo.Zigbee_SmvTargetSnapshot ADD MachineProcessID NVARCHAR(80) NULL;
END;
GO

PRINT N'Kolom MachineID / MachineProcessID siap (OperatorProcess + SmvTargetSnapshot).';
GO
