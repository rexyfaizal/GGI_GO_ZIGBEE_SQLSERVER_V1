/*
 Fase A — sewingiot + prefix Zigbee_
 Operator: pakai dbo.employee (rfid_no / nik / name / branchdetail / bagian)
 Tidak membuat tabel operator baru.
 Jalankan di SSMS pada server 10.5.0.107,1433
*/
USE [sewingiot];
GO
SET ANSI_NULLS ON;
SET QUOTED_IDENTIFIER ON;
GO

IF OBJECT_ID(N'dbo.Zigbee_DeviceState', N'U') IS NULL
BEGIN
 CREATE TABLE dbo.Zigbee_DeviceState (
    DeviceIEEE VARCHAR(18) NOT NULL CONSTRAINT PK_Zigbee_DeviceState PRIMARY KEY,
    FriendlyName NVARCHAR(100) NULL,
    LastOutputTotal BIGINT NOT NULL,
    LastLogin TINYINT NOT NULL,
    LastRFID VARCHAR(10) NULL,
    FirstSeenUtc DATETIME2(3) NOT NULL,
    LastSeenUtc DATETIME2(3) NOT NULL,
    LastStatus VARCHAR(32) NOT NULL,
    CONSTRAINT CK_Zigbee_StateLogin CHECK (LastLogin IN (0,1))
 );
END;
GO

IF OBJECT_ID(N'dbo.Zigbee_OutputLog', N'U') IS NULL
BEGIN
 CREATE TABLE dbo.Zigbee_OutputLog (
    ID BIGINT IDENTITY(1,1) NOT NULL CONSTRAINT PK_Zigbee_OutputLog PRIMARY KEY,
    DeviceIEEE VARCHAR(18) NOT NULL,
    FriendlyName NVARCHAR(100) NULL,
    EventTimeUtc DATETIME2(3) NOT NULL,
    BusinessDateWIB AS CONVERT(date,DATEADD(HOUR,7,EventTimeUtc)) PERSISTED,
    DeviceTotal BIGINT NOT NULL,
    QtyDelta INT NOT NULL,
    RFID VARCHAR(10) NULL,
    NIK NVARCHAR(255) NULL,
    Nama NVARCHAR(255) NULL,
    Factory NVARCHAR(255) NULL,
    Line NVARCHAR(30) NULL,
    Proses NVARCHAR(150) NULL,
    RecordStatus VARCHAR(20) NOT NULL,
    SourceTopic NVARCHAR(200) NULL,
    CONSTRAINT UQ_Zigbee_OutputOnce UNIQUE(DeviceIEEE,DeviceTotal),
    CONSTRAINT CK_Zigbee_OutputPositive CHECK (QtyDelta>0),
    CONSTRAINT CK_Zigbee_OutputStatus CHECK (RecordStatus IN ('ACCEPTED','UNASSIGNED'))
 );
 CREATE INDEX IX_Zigbee_OutputDate ON dbo.Zigbee_OutputLog(BusinessDateWIB,Factory,Line);
END;
GO

IF OBJECT_ID(N'dbo.Zigbee_DeviceEvent', N'U') IS NULL
BEGIN
 CREATE TABLE dbo.Zigbee_DeviceEvent (
    ID BIGINT IDENTITY(1,1) NOT NULL CONSTRAINT PK_Zigbee_DeviceEvent PRIMARY KEY,
    EventTimeUtc DATETIME2(3) NOT NULL CONSTRAINT DF_Zigbee_EventTime DEFAULT SYSUTCDATETIME(),
    DeviceIEEE VARCHAR(18) NOT NULL,
    EventType VARCHAR(40) NOT NULL,
    LoginStatus TINYINT NULL,
    RFID VARCHAR(10) NULL,
    DeviceTotal BIGINT NULL,
    Note NVARCHAR(255) NULL
 );
END;
GO

CREATE OR ALTER PROCEDURE dbo.usp_Zigbee_SaveSnapshotV2
  @DeviceIEEE VARCHAR(18),
  @FriendlyName NVARCHAR(100),
  @SourceTopic NVARCHAR(200),
  @OutputTotal BIGINT,
  @Login TINYINT,
  @RFID VARCHAR(10)
AS
BEGIN
 SET NOCOUNT ON;
 SET XACT_ABORT ON;
 SET TRANSACTION ISOLATION LEVEL SERIALIZABLE;
 IF @DeviceIEEE IS NULL OR LEN(@DeviceIEEE)<>18 OR @DeviceIEEE NOT LIKE '0x%'
    THROW 51101, 'Invalid DeviceIEEE', 1;
 IF @OutputTotal IS NULL OR @OutputTotal<0 OR @OutputTotal>16000000
    THROW 51102, 'Invalid output_total', 1;
 IF @Login IS NULL OR @Login NOT IN (0,1)
    THROW 51103, 'Invalid login', 1;
 IF @RFID IS NOT NULL AND @RFID<>'' AND (LEN(@RFID)<>10 OR @RFID LIKE '%[^0-9]%')
    THROW 51104, 'Invalid RFID', 1;

 DECLARE @Now DATETIME2(3)=SYSUTCDATETIME();
 DECLARE @OldTotal BIGINT=NULL, @OldLogin TINYINT=NULL, @OldRFID VARCHAR(10)=NULL;
 DECLARE @OldSeen DATETIME2(3)=NULL;
 DECLARE @Qty INT=0, @Result VARCHAR(40)='NO_CHANGE';
 DECLARE @RealRFID VARCHAR(10)=CASE WHEN @Login=1 THEN NULLIF(NULLIF(@RFID,''),'0000000000') ELSE NULL END;
 DECLARE @Nik NVARCHAR(255)=NULL,@Nama NVARCHAR(255)=NULL,@Factory NVARCHAR(255)=NULL,@Line NVARCHAR(30)=NULL,@Proses NVARCHAR(150)=NULL;
 DECLARE @UnsafeAttribution BIT=0;

 BEGIN TRANSACTION;
 SELECT @OldTotal=LastOutputTotal,@OldLogin=LastLogin,@OldRFID=LastRFID,@OldSeen=LastSeenUtc
 FROM dbo.Zigbee_DeviceState WITH (UPDLOCK,HOLDLOCK)
 WHERE DeviceIEEE=@DeviceIEEE;

 IF @OldTotal IS NULL
 BEGIN
  INSERT INTO dbo.Zigbee_DeviceState(DeviceIEEE,FriendlyName,LastOutputTotal,LastLogin,LastRFID,FirstSeenUtc,LastSeenUtc,LastStatus)
  VALUES(@DeviceIEEE,@FriendlyName,@OutputTotal,@Login,@RealRFID,@Now,@Now,'BASELINE');
  INSERT INTO dbo.Zigbee_DeviceEvent(DeviceIEEE,EventType,LoginStatus,RFID,DeviceTotal,Note)
  VALUES(@DeviceIEEE,'BASELINE',@Login,@RealRFID,@OutputTotal,N'Snapshot pertama = checkpoint; total historis tidak di-insert');
  SET @Result='BASELINE';
 END
 ELSE IF @OutputTotal<@OldTotal
 BEGIN
  INSERT INTO dbo.Zigbee_DeviceEvent(DeviceIEEE,EventType,LoginStatus,RFID,DeviceTotal,Note)
  VALUES(@DeviceIEEE,'COUNTER_BACKWARD',@Login,@RealRFID,@OutputTotal,CONCAT(N'checkpoint=',@OldTotal,N'; periksa reset / event terlambat'));
  UPDATE dbo.Zigbee_DeviceState SET LastSeenUtc=@Now,LastStatus='COUNTER_BACKWARD' WHERE DeviceIEEE=@DeviceIEEE;
  SET @Result='COUNTER_BACKWARD';
 END
 ELSE
 BEGIN
  IF @OldLogin<>@Login OR ISNULL(@OldRFID,'')<>ISNULL(@RealRFID,'')
  BEGIN
   INSERT INTO dbo.Zigbee_DeviceEvent(DeviceIEEE,EventType,LoginStatus,RFID,DeviceTotal,Note)
   VALUES(@DeviceIEEE,CASE WHEN @Login=0 THEN 'LOGOUT' WHEN @OldLogin=1 THEN 'SWITCH' ELSE 'LOGIN' END,
          @Login,@RealRFID,@OutputTotal,N'Login lokal firmware, belum diotorisasi SQL');
  END;
  IF @OutputTotal>@OldTotal
  BEGIN
   SET @Qty=CONVERT(INT,@OutputTotal-@OldTotal);
   IF @Login=1 AND @RealRFID IS NOT NULL
   BEGIN
    -- Master operator: dbo.employee
    -- Factory <- branchdetail, Proses <- bagian, Line belum ada di employee
    SELECT TOP (1)
           @Nik=LTRIM(RTRIM(nik)),
           @Nama=LTRIM(RTRIM(name)),
           @Factory=LTRIM(RTRIM(branchdetail)),
           @Proses=LTRIM(RTRIM(bagian))
      FROM dbo.employee
     WHERE LTRIM(RTRIM(rfid_no))=@RealRFID;
   END;
   IF @OldLogin<>@Login OR ISNULL(@OldRFID,'')<>ISNULL(@RealRFID,'') OR
      @Login<>1 OR @RealRFID IS NULL OR DATEDIFF(SECOND,@OldSeen,@Now)>300
      SET @UnsafeAttribution=1;

   INSERT INTO dbo.Zigbee_OutputLog(DeviceIEEE,FriendlyName,EventTimeUtc,DeviceTotal,QtyDelta,
       RFID,NIK,Nama,Factory,Line,Proses,RecordStatus,SourceTopic)
   VALUES(@DeviceIEEE,@FriendlyName,@Now,@OutputTotal,@Qty,
       @RealRFID,@Nik,@Nama,@Factory,@Line,@Proses,
       CASE WHEN @Nik IS NULL OR @UnsafeAttribution=1 THEN 'UNASSIGNED' ELSE 'ACCEPTED' END,
       @SourceTopic);

   IF @Nik IS NULL OR @UnsafeAttribution=1
   BEGIN
    SET @Result='UNASSIGNED';
    INSERT INTO dbo.Zigbee_DeviceEvent(DeviceIEEE,EventType,LoginStatus,RFID,DeviceTotal,Note)
    VALUES(@DeviceIEEE,'ATTRIBUTION_REVIEW',@Login,@RealRFID,@OutputTotal,
        N'Operator tidak ditemukan di dbo.employee / sesi berubah / laporan terlambat');
   END
   ELSE SET @Result='INSERTED';
  END;
  UPDATE dbo.Zigbee_DeviceState
     SET FriendlyName=@FriendlyName,LastOutputTotal=@OutputTotal,LastLogin=@Login,
         LastRFID=@RealRFID,LastSeenUtc=@Now,LastStatus=@Result
   WHERE DeviceIEEE=@DeviceIEEE;
 END;
 COMMIT TRANSACTION;
 SELECT @Result AS Result,@Qty AS QtyDelta;
END;
GO

CREATE OR ALTER VIEW dbo.vw_Zigbee_DailyOutput
AS
SELECT BusinessDateWIB AS TanggalWIB,Factory,Line,Proses,NIK,Nama,
       SUM(QtyDelta) AS TotalPCS,COUNT_BIG(*) AS JumlahLaporan
  FROM dbo.Zigbee_OutputLog
 WHERE RecordStatus='ACCEPTED'
 GROUP BY BusinessDateWIB,Factory,Line,Proses,NIK,Nama;
GO

PRINT N'sewingiot Zigbee schema siap. Operator dari dbo.employee (contoh uji: rfid_no=0003829718).';
GO
