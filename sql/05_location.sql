/*
 Menu Location: Line + plotting operator/device per proses.
 Sumber daftar proses : dbo.gcc_smv_process (hanya dibaca)
 Sumber operator      : dbo.employee (hanya dibaca)
 Jalankan di SSMS pada server 10.5.0.107,1433 (akun dengan hak CREATE TABLE).
 Aman dijalankan berulang (idempotent).

 Hak yang dibutuhkan akun service dashboard:
   SELECT, INSERT, UPDATE pada dbo.Zigbee_Line dan dbo.Zigbee_LineAssignment
   SELECT pada dbo.gcc_smv_process, dbo.employee, dbo.Zigbee_DeviceState
*/
USE [sewingiot];
GO

IF OBJECT_ID(N'dbo.Zigbee_Line', N'U') IS NULL
BEGIN
 CREATE TABLE dbo.Zigbee_Line (
    LineID INT IDENTITY(1,1) NOT NULL CONSTRAINT PK_Zigbee_Line PRIMARY KEY,
    LineName NVARCHAR(50) NOT NULL,
    Factory NVARCHAR(100) NULL,
    Active BIT NOT NULL CONSTRAINT DF_Zigbee_Line_Active DEFAULT 1,
    CreatedUtc DATETIME2(3) NOT NULL CONSTRAINT DF_Zigbee_Line_Created DEFAULT SYSUTCDATETIME(),
    CONSTRAINT UQ_Zigbee_LineName UNIQUE (LineName)
 );
END;
GO

IF OBJECT_ID(N'dbo.Zigbee_LineAssignment', N'U') IS NULL
BEGIN
 CREATE TABLE dbo.Zigbee_LineAssignment (
    ID BIGINT IDENTITY(1,1) NOT NULL CONSTRAINT PK_Zigbee_LineAssignment PRIMARY KEY,
    LineID INT NOT NULL CONSTRAINT FK_Zigbee_LineAssignment_Line REFERENCES dbo.Zigbee_Line(LineID),
    WoNo NVARCHAR(50) NOT NULL,
    SmvProcessID BIGINT NOT NULL,            -- = dbo.gcc_smv_process.id
    NamaProses NVARCHAR(500) NULL,           -- snapshot nama proses saat plotting
    NIK NVARCHAR(255) NULL,
    Nama NVARCHAR(255) NULL,                 -- snapshot nama operator saat plotting
    DeviceIEEE VARCHAR(18) NULL,
    TargetPerHour DECIMAL(10,2) NULL,
    ValidFromUtc DATETIME2(3) NOT NULL CONSTRAINT DF_Zigbee_LineAssign_From DEFAULT SYSUTCDATETIME(),
    ValidToUtc DATETIME2(3) NULL,            -- NULL = plotting aktif
    UpdatedBy NVARCHAR(100) NULL
 );
END;
GO

-- Satu proses di satu line hanya boleh punya 1 plotting aktif.
IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name = N'UX_Zigbee_LineAssign_ActiveProcess')
 CREATE UNIQUE INDEX UX_Zigbee_LineAssign_ActiveProcess
   ON dbo.Zigbee_LineAssignment (LineID, SmvProcessID) WHERE ValidToUtc IS NULL;
GO

-- Satu device hanya boleh dipasang di 1 plotting aktif.
IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name = N'UX_Zigbee_LineAssign_ActiveDevice')
 CREATE UNIQUE INDEX UX_Zigbee_LineAssign_ActiveDevice
   ON dbo.Zigbee_LineAssignment (DeviceIEEE) WHERE ValidToUtc IS NULL AND DeviceIEEE IS NOT NULL;
GO

IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name = N'IX_Zigbee_LineAssign_Wo')
 CREATE INDEX IX_Zigbee_LineAssign_Wo ON dbo.Zigbee_LineAssignment (WoNo, LineID);
GO

-- Line awal (boleh diubah / ditambah dari menu Location).
INSERT INTO dbo.Zigbee_Line (LineName)
SELECT v.n FROM (VALUES (N'Line 01'), (N'Line 02'), (N'Line 03')) v(n)
WHERE NOT EXISTS (SELECT 1 FROM dbo.Zigbee_Line l WHERE l.LineName = v.n);
GO

PRINT N'Menu Location siap: dbo.Zigbee_Line, dbo.Zigbee_LineAssignment.';
GO
