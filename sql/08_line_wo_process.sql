/*
 Menu Location: WO per line + proses per operator.
 Jalankan SETELAH 06_line_operator.sql dan 07_line_factory.sql. Aman dijalankan berulang (idempotent).

 Alur data:
   Zigbee_Line (factory + line)
     -> Zigbee_LineWO           : WO yang sedang jalan di line (satu aktif per line)
     -> Zigbee_LineOperator     : operator di line (sudah ada dari 06)
        -> Zigbee_OperatorProcess : proses yang dikerjakan operator, dari dbo.gcc_smv_process milik WO line

 Sumber WO / proses (hanya dibaca): dbo.gcc_smv_process
 Hak akun service dashboard:
   SELECT, INSERT, UPDATE pada dbo.Zigbee_LineWO dan dbo.Zigbee_OperatorProcess
   SELECT pada dbo.gcc_smv_process
*/
USE [sewingiot];
GO

IF OBJECT_ID(N'dbo.Zigbee_LineWO', N'U') IS NULL
BEGIN
 CREATE TABLE dbo.Zigbee_LineWO (
    ID BIGINT IDENTITY(1,1) NOT NULL CONSTRAINT PK_Zigbee_LineWO PRIMARY KEY,
    LineID INT NOT NULL CONSTRAINT FK_Zigbee_LineWO_Line REFERENCES dbo.Zigbee_Line(LineID),
    WoNo NVARCHAR(50) NOT NULL,
    Style NVARCHAR(100) NULL,               -- salinan dari gcc_smv_process saat WO dipilih
    Buyer NVARCHAR(200) NULL,
    Item NVARCHAR(200) NULL,
    ValidFromUtc DATETIME2(3) NOT NULL CONSTRAINT DF_Zigbee_LineWO_From DEFAULT SYSUTCDATETIME(),
    ValidToUtc DATETIME2(3) NULL,           -- NULL = WO masih jalan di line ini
    UpdatedBy NVARCHAR(100) NULL
 );
END;
GO

-- Satu line hanya punya satu WO aktif. Ganti WO = baris lama ditutup (riwayat tetap ada).
IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name = N'UX_Zigbee_LineWO_Active' AND object_id = OBJECT_ID(N'dbo.Zigbee_LineWO'))
 CREATE UNIQUE INDEX UX_Zigbee_LineWO_Active ON dbo.Zigbee_LineWO (LineID) WHERE ValidToUtc IS NULL;
GO

IF OBJECT_ID(N'dbo.Zigbee_OperatorProcess', N'U') IS NULL
BEGIN
 CREATE TABLE dbo.Zigbee_OperatorProcess (
    ID BIGINT IDENTITY(1,1) NOT NULL CONSTRAINT PK_Zigbee_OperatorProcess PRIMARY KEY,
    LineID INT NOT NULL CONSTRAINT FK_Zigbee_OperatorProcess_Line REFERENCES dbo.Zigbee_Line(LineID),
    NIK NVARCHAR(255) NOT NULL,
    WoNo NVARCHAR(50) NOT NULL,
    SmvProcessID BIGINT NOT NULL,           -- = dbo.gcc_smv_process.id
    NamaProses NVARCHAR(500) NULL,          -- salinan nama proses saat dipilih
    TargetPerHour DECIMAL(10,2) NULL,       -- default dari output_per_h
    ValidFromUtc DATETIME2(3) NOT NULL CONSTRAINT DF_Zigbee_OperatorProcess_From DEFAULT SYSUTCDATETIME(),
    ValidToUtc DATETIME2(3) NULL,           -- NULL = proses masih dikerjakan
    UpdatedBy NVARCHAR(100) NULL
 );
END;
GO

-- Satu operator hanya punya satu proses aktif.
IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name = N'UX_Zigbee_OperatorProcess_ActiveNik' AND object_id = OBJECT_ID(N'dbo.Zigbee_OperatorProcess'))
 CREATE UNIQUE INDEX UX_Zigbee_OperatorProcess_ActiveNik ON dbo.Zigbee_OperatorProcess (NIK) WHERE ValidToUtc IS NULL;
GO

IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name = N'IX_Zigbee_OperatorProcess_Line' AND object_id = OBJECT_ID(N'dbo.Zigbee_OperatorProcess'))
 CREATE INDEX IX_Zigbee_OperatorProcess_Line ON dbo.Zigbee_OperatorProcess (LineID) WHERE ValidToUtc IS NULL;
GO

PRINT N'WO per line dan proses per operator siap: dbo.Zigbee_LineWO, dbo.Zigbee_OperatorProcess.';
GO
