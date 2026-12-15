/*
 Menu Location (fokus): Line + Operator.
 Operator dipilih dari dbo.employee (hanya dibaca).
 Aman dijalankan berulang (idempotent). Berdiri sendiri: tidak perlu 05_location.sql.
 Jalankan di SSMS pada server 10.5.0.107,1433 (akun dengan hak CREATE TABLE).

 Hak akun service dashboard:
   SELECT, INSERT, UPDATE pada dbo.Zigbee_Line dan dbo.Zigbee_LineOperator
   SELECT pada dbo.employee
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

IF OBJECT_ID(N'dbo.Zigbee_LineOperator', N'U') IS NULL
BEGIN
 CREATE TABLE dbo.Zigbee_LineOperator (
    ID BIGINT IDENTITY(1,1) NOT NULL CONSTRAINT PK_Zigbee_LineOperator PRIMARY KEY,
    LineID INT NOT NULL CONSTRAINT FK_Zigbee_LineOperator_Line REFERENCES dbo.Zigbee_Line(LineID),
    NIK NVARCHAR(255) NOT NULL,
    Nama NVARCHAR(255) NULL,                 -- salinan nama saat operator dipilih SPV
    ValidFromUtc DATETIME2(3) NOT NULL CONSTRAINT DF_Zigbee_LineOperator_From DEFAULT SYSUTCDATETIME(),
    ValidToUtc DATETIME2(3) NULL,            -- NULL = masih aktif di line ini
    UpdatedBy NVARCHAR(100) NULL
 );
END;
GO

-- Satu operator hanya boleh aktif di satu line. Pindah line = baris lama ditutup (riwayat tetap ada).
IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name = N'UX_Zigbee_LineOperator_ActiveNik')
 CREATE UNIQUE INDEX UX_Zigbee_LineOperator_ActiveNik
   ON dbo.Zigbee_LineOperator (NIK) WHERE ValidToUtc IS NULL;
GO

IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name = N'IX_Zigbee_LineOperator_Line')
 CREATE INDEX IX_Zigbee_LineOperator_Line ON dbo.Zigbee_LineOperator (LineID) WHERE ValidToUtc IS NULL;
GO

-- Line awal (boleh ditambah dari menu Location).
INSERT INTO dbo.Zigbee_Line (LineName)
SELECT v.n FROM (VALUES (N'Line 01'), (N'Line 02'), (N'Line 03')) v(n)
WHERE NOT EXISTS (SELECT 1 FROM dbo.Zigbee_Line l WHERE l.LineName = v.n);
GO

PRINT N'Menu Location siap: dbo.Zigbee_Line, dbo.Zigbee_LineOperator.';
GO
