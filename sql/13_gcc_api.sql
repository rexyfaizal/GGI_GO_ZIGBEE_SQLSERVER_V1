/*
 Integrasi API GCC (SMV Realtime Balancing):
 1. Tabel mapping Line Dashboard <-> Line API GCC (dbo.Zigbee_LineGccMap)
 2. Kolom referensi GCC pada dbo.Zigbee_OperatorProcess (GccLineID, MachineType, CodeSession)
 3. Tabel snapshot target per jam/shift dari API GCC (dbo.Zigbee_SmvTargetSnapshot)

 Jalankan manual di SSMS. Aman dijalankan berulang (idempotent).
*/
USE [sewingiot];
GO

IF OBJECT_ID(N'dbo.Zigbee_LineGccMap', N'U') IS NULL
BEGIN
 CREATE TABLE dbo.Zigbee_LineGccMap (
    LineID       INT           NOT NULL CONSTRAINT PK_Zigbee_LineGccMap PRIMARY KEY
                                        CONSTRAINT FK_Zigbee_LineGccMap_Line REFERENCES dbo.Zigbee_Line(LineID),
    GccLineID    INT           NOT NULL,
    GccBranch    NVARCHAR(50)  NULL,
    GccLineLabel NVARCHAR(100) NULL,
    UpdatedAtUtc DATETIME2(3)  NOT NULL CONSTRAINT DF_Zigbee_LineGccMap_Upd DEFAULT SYSUTCDATETIME(),
    UpdatedBy    NVARCHAR(100) NULL
 );
END;
GO

IF COL_LENGTH(N'dbo.Zigbee_OperatorProcess', N'GccLineID') IS NULL
BEGIN
 ALTER TABLE dbo.Zigbee_OperatorProcess ADD GccLineID INT NULL;
END;
GO

IF COL_LENGTH(N'dbo.Zigbee_OperatorProcess', N'MachineType') IS NULL
BEGIN
 ALTER TABLE dbo.Zigbee_OperatorProcess ADD MachineType NVARCHAR(150) NULL;
END;
GO

IF COL_LENGTH(N'dbo.Zigbee_OperatorProcess', N'CodeSession') IS NULL
BEGIN
 ALTER TABLE dbo.Zigbee_OperatorProcess ADD CodeSession NVARCHAR(80) NULL;
END;
GO

IF OBJECT_ID(N'dbo.Zigbee_SmvTargetSnapshot', N'U') IS NULL
BEGIN
 CREATE TABLE dbo.Zigbee_SmvTargetSnapshot (
    ID                   BIGINT        IDENTITY(1,1) NOT NULL CONSTRAINT PK_Zigbee_SmvTargetSnapshot PRIMARY KEY,
    LineID               INT           NOT NULL CONSTRAINT FK_Zigbee_SmvTargetSnapshot_Line REFERENCES dbo.Zigbee_Line(LineID),
    GccLineID            INT           NOT NULL,
    CodeSession          NVARCHAR(80)  NOT NULL,
    WorkDate             DATE          NOT NULL,
    ShiftNo              INT           NOT NULL,
    OutputHour           INT           NULL,
    WoNo                 NVARCHAR(50)  NULL,
    Style                NVARCHAR(100) NULL,
    NIK                  NVARCHAR(50)  NOT NULL,
    OperatorName         NVARCHAR(200) NULL,
    ProcessID            BIGINT        NOT NULL,
    ProcessName          NVARCHAR(500) NULL,
    MachineType          NVARCHAR(150) NULL,
    CapacityPerHour      DECIMAL(10,2) NULL,
    TargetThisPeriod     INT           NULL,
    TargetUntilPeriodEnd INT           NULL,
    TargetPerShift       INT           NULL,
    TargetPerDay         INT           NULL,
    SyncedAtUtc          DATETIME2(3)  NOT NULL CONSTRAINT DF_Zigbee_SmvTargetSnapshot_Sync DEFAULT SYSUTCDATETIME()
 );
END;
GO

IF NOT EXISTS (SELECT 1 FROM sys.indexes
                WHERE name = N'IX_Zigbee_SmvTargetSnapshot_Lookup'
                  AND object_id = OBJECT_ID(N'dbo.Zigbee_SmvTargetSnapshot'))
BEGIN
 CREATE INDEX IX_Zigbee_SmvTargetSnapshot_Lookup
     ON dbo.Zigbee_SmvTargetSnapshot (WorkDate, LineID, ShiftNo, NIK, ProcessID);
END;
GO

PRINT N'Skema integrasi API GCC siap: Zigbee_LineGccMap, Zigbee_SmvTargetSnapshot, dan kolom GCC di Zigbee_OperatorProcess.';
GO
